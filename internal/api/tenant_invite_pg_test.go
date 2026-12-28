//go:build pg

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/F31/ppts/internal/membership"
	"github.com/F31/ppts/internal/tenant"
)

func TestTenantInvitationFlowPG(t *testing.T) {
	dsn := testDSNOrSkip(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	defer pool.Close()

	t.Setenv("PPTS_REGISTER_DAILY_PER_IP", "0")
	const secret, pepper = "invite-test-secret", "invite-test-pepper"
	server := httptest.NewServer(NewHandler(nil, nil, nil, nil, nil, nil, pool,
		Options{DevHeaders: true, JWTSecret: secret, PasswordPepper: pepper, Auth: NewJWTAuthenticator(secret), Members: membership.NewPGStore(pool)}))
	defer server.Close()

	prefix := "inv" + strconv.FormatInt(time.Now().UnixNano(), 36)
	email := func(name string) string { return prefix + "+" + name + "@example.com" }
	var tenantIDs []string
	defer func() {
		cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, id := range tenantIDs {
			_, _ = pool.Exec(cctx, `DELETE FROM tenants WHERE id=$1`, id)
		}
		_, _ = pool.Exec(cctx, `DELETE FROM users WHERE email LIKE $1`, prefix+"+%")
	}()

	call := func(method, path, token string, body any) (*http.Response, map[string]any) {
		t.Helper()
		var raw []byte
		if body != nil {
			raw, _ = json.Marshal(body)
		}
		req, err := http.NewRequest(method, server.URL+path, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		var out map[string]any
		if err := json.Unmarshal(data, &out); err != nil {
			out = map[string]any{"_raw": string(data)}
		}
		return resp, out
	}

	// 1) 注册组织管理员与另一个个人账号。
	resp, admin := call(http.MethodPost, "/auth/register", "", map[string]any{
		"account": email("admin"), "password": "Str0ng-Passw0rd-9", "account_type": "organization", "org_name": "邀请测试组织" + prefix,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("admin register: %d %v", resp.StatusCode, admin)
	}
	orgTenantID := admin["tenant_id"].(string)
	adminToken := admin["access_token"].(string)
	tenantIDs = append(tenantIDs, orgTenantID)

	resp, personal := call(http.MethodPost, "/auth/register", "", map[string]any{
		"account": email("other"), "password": "Str0ng-Passw0rd-9", "account_type": "personal",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("other register: %d %v", resp.StatusCode, personal)
	}
	tenantIDs = append(tenantIDs, personal["tenant_id"].(string))

	// 2) 邀请未注册邮箱加入组织（带 ROLE_ 前缀的角色也归一化为 editor）。
	resp, inv := call(http.MethodPost, "/tenant-invitations", adminToken, map[string]any{
		"email": strings.ToUpper(email("newbie")), "role": "ROLE_EDITOR",
	})
	if resp.StatusCode != http.StatusCreated || inv["status"] != "invited" {
		t.Fatalf("create invitation: %d %v", resp.StatusCode, inv)
	}
	invURL := inv["url"].(string)
	pubToken := strings.TrimPrefix(invURL, "/invite/")

	// 3) 未登录凭 token 查看邀请最小信息。
	resp, pubInfo := call(http.MethodGet, "/public-invitations/"+pubToken, "", nil)
	if resp.StatusCode != http.StatusOK || pubInfo["email"] != email("newbie") || pubInfo["role"] != "editor" {
		t.Fatalf("public info: %d %v", resp.StatusCode, pubInfo)
	}
	if pubInfo["tenantName"] == "" {
		t.Fatalf("missing tenant name: %v", pubInfo)
	}

	// 弱密码拒绝且邀请不被消耗。
	resp, weak := call(http.MethodPost, "/public-invitations/"+pubToken+"/register", "", map[string]any{"password": "short"})
	if resp.StatusCode != http.StatusBadRequest || weak["code"] != "weak_password" {
		t.Fatalf("weak password: %d %v", resp.StatusCode, weak)
	}

	// 4) 受邀人设置密码直接落入受邀组织租户，角色为 editor。
	resp, joined := call(http.MethodPost, "/public-invitations/"+pubToken+"/register", "", map[string]any{
		"password": "Str0ng-Join-Pass-88", "username": "newbie01",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register by invite: %d %v", resp.StatusCode, joined)
	}
	if joined["tenant_id"] != orgTenantID {
		t.Fatalf("joined wrong tenant: got %v want %v", joined["tenant_id"], orgTenantID)
	}
	memberToken := joined["access_token"].(string)
	_ = memberToken

	resp, sess := call(http.MethodGet, "/auth/session", memberToken, nil)
	if resp.StatusCode != http.StatusOK || sess["tenant_id"] != orgTenantID || sess["role"] != "ROLE_EDITOR" {
		t.Fatalf("member session: %d %v", resp.StatusCode, sess)
	}

	// 受邀账号可正常用邮箱密码登录，且登录租户仍是受邀组织。
	resp, loginOut := call(http.MethodPost, "/auth/email-login", "", map[string]any{
		"account": email("newbie"), "password": "Str0ng-Join-Pass-88",
	})
	if resp.StatusCode != http.StatusOK || loginOut["tenant_id"] != orgTenantID {
		t.Fatalf("member login: %d %v", resp.StatusCode, loginOut)
	}

	// 5) 邀请一次性：再次消费或查看均 404。
	resp, _ = call(http.MethodPost, "/public-invitations/"+pubToken+"/register", "", map[string]any{"password": "Str0ng-Join-Pass-88"})
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("replay should 404, got %d", resp.StatusCode)
	}
	resp, _ = call(http.MethodGet, "/public-invitations/"+pubToken, "", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("consumed public get should 404, got %d", resp.StatusCode)
	}

	// 6) 已是本租户成员 → already_member；异租户已注册邮箱 → 409 明确拒绝。
	resp, dup := call(http.MethodPost, "/tenant-invitations", adminToken, map[string]any{"email": email("newbie"), "role": "viewer"})
	if resp.StatusCode != http.StatusOK || dup["status"] != "already_member" {
		t.Fatalf("duplicate invite: %d %v", resp.StatusCode, dup)
	}
	resp, conflict := call(http.MethodPost, "/tenant-invitations", adminToken, map[string]any{"email": email("other"), "role": "viewer"})
	if resp.StatusCode != http.StatusConflict || conflict["code"] != "email_bound_to_other_space" {
		t.Fatalf("other space invite: %d %v", resp.StatusCode, conflict)
	}

	// 7) owner 角色不可通过邀请授予；非管理员成员不能邀请。
	resp, _ = call(http.MethodPost, "/tenant-invitations", adminToken, map[string]any{"email": email("x"), "role": "owner"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("owner role invite should 400, got %d", resp.StatusCode)
	}
	resp, _ = call(http.MethodPost, "/tenant-invitations", memberToken, map[string]any{"email": email("y"), "role": "viewer"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-admin invite should 403, got %d", resp.StatusCode)
	}

	// 8) 撤销与过期邀请不可再使用。
	resp, revInv := call(http.MethodPost, "/tenant-invitations", adminToken, map[string]any{"email": email("revoke"), "role": "viewer"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create revoke target: %d %v", resp.StatusCode, revInv)
	}
	resp, revOut := call(http.MethodPost, "/tenant-invitations/"+revInv["id"].(string)+"/revoke", adminToken, map[string]any{})
	if resp.StatusCode != http.StatusOK || revOut["revoked"] != true {
		t.Fatalf("revoke: %d %v", resp.StatusCode, revOut)
	}
	resp, _ = call(http.MethodGet, "/public-invitations/"+strings.TrimPrefix(revInv["url"].(string), "/invite/"), "", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("revoked public get should 404, got %d", resp.StatusCode)
	}

	resp, expInv := call(http.MethodPost, "/tenant-invitations", adminToken, map[string]any{"email": email("expire"), "role": "viewer"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create expire target: %d %v", resp.StatusCode, expInv)
	}
	// 在租户事务内把有效期改到过去，验证过期拒绝。
	if err := tenant.Run(ctx, pool, orgTenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE tenant_invitations SET expires_at = now() - interval '1 hour' WHERE id=$1`, expInv["id"].(string))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	resp, _ = call(http.MethodGet, "/public-invitations/"+strings.TrimPrefix(expInv["url"].(string), "/invite/"), "", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expired public get should 404, got %d", resp.StatusCode)
	}
}
