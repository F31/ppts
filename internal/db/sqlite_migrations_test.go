package db

import (
	"context"
	"encoding/json"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/F31/ppts/migrations"
)

// nonConstantAddColumnRe 匹配 ALTER TABLE ... ADD COLUMN 中带「括号表达式默认值」的行。
// SQLite 仅在目标表为空时允许该写法；一旦表已有数据（升级路径）会报
// "Cannot add a column with non-constant default"。测试库是空库，MigrateSQLite 用例
// 覆盖不到，故用静态门禁直接拦截这类迁移。
var nonConstantAddColumnRe = regexp.MustCompile(`(?i)ADD\s+COLUMN[^;]*DEFAULT\s*\(`)

// 0022 必须在补唯一索引前合并存量重名：先把项目搬到最早的分组，再删重复行。
// 只跑空库看不到这条路径，必须先用旧 schema 造出重名再应用新迁移。
func TestSQLiteFoldersUniqueMigrationMergesDuplicates(t *testing.T) {
	ctx := context.Background()
	sqldb, err := OpenSQLite(ctx, ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = sqldb.Close() })
	fsys, err := migrations.SQLite()
	if err != nil {
		t.Fatalf("sqlite fs: %v", err)
	}
	names, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	sort.Strings(names)
	for _, name := range names {
		if name >= "0022_folders_unique_name.sql" {
			break
		}
		body, err := fs.ReadFile(fsys, name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if _, err := sqldb.ExecContext(ctx, string(body)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}

	const tenant = "t1"
	if _, err := sqldb.ExecContext(ctx, `INSERT INTO tenants(id,name) VALUES(?,?)`, tenant, "测试"); err != nil {
		t.Fatalf("seed tenant: %v", err)
	}
	for _, row := range []struct{ id, created string }{
		{"fold-old", "2026-01-01T00:00:00Z"},
		{"fold-new", "2026-02-01T00:00:00Z"},
	} {
		if _, err := sqldb.ExecContext(ctx,
			`INSERT INTO folders(id,tenant_id,name,created_at) VALUES(?,?,?,?)`,
			row.id, tenant, "重复分组", row.created); err != nil {
			t.Fatalf("seed folder %s: %v", row.id, err)
		}
	}
	if _, err := sqldb.ExecContext(ctx,
		`INSERT INTO projects(id,tenant_id,owner_user,title,folder_id) VALUES(?,?,?,?,?)`,
		"p1", tenant, "u1", "项目", "fold-new"); err != nil {
		t.Fatalf("seed project: %v", err)
	}

	body, err := fs.ReadFile(fsys, "0022_folders_unique_name.sql")
	if err != nil {
		t.Fatalf("read 0022: %v", err)
	}
	if _, err := sqldb.ExecContext(ctx, string(body)); err != nil {
		t.Fatalf("apply 0022: %v", err)
	}

	var count int
	if err := sqldb.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM folders WHERE tenant_id=? AND name=?`, tenant, "重复分组").Scan(&count); err != nil {
		t.Fatalf("count folders: %v", err)
	}
	if count != 1 {
		t.Fatalf("folders after migration = %d, want 1", count)
	}
	var folderID string
	if err := sqldb.QueryRowContext(ctx, `SELECT folder_id FROM projects WHERE id='p1'`).Scan(&folderID); err != nil {
		t.Fatalf("read project folder: %v", err)
	}
	if folderID != "fold-old" {
		t.Fatalf("project folder = %q, want fold-old（最早的分组保留）", folderID)
	}
	if _, err := sqldb.ExecContext(ctx,
		`INSERT INTO folders(id,tenant_id,name) VALUES(?,?,?)`, "fold-dup", tenant, "重复分组"); err == nil {
		t.Fatal("唯一索引没有拦住重名分组")
	}
}

// 0028 必须把旧 TTS/ASR 协议行改为 custom_http 并写入默认映射（TTS siliconflow 带远端克隆），
// 同时回填 voice_clones 的空绑定与旧协议快照；只跑空库覆盖不到数据迁移路径。
func TestSQLiteUnifyCustomHTTPGatewaysMigration(t *testing.T) {
	ctx := context.Background()
	sqldb, err := OpenSQLite(ctx, ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = sqldb.Close() })
	fsys, err := migrations.SQLite()
	if err != nil {
		t.Fatalf("sqlite fs: %v", err)
	}
	names, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	sort.Strings(names)
	for _, name := range names {
		if name >= "0028_unify_custom_http_gateways.sql" {
			break
		}
		body, err := fs.ReadFile(fsys, name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if _, err := sqldb.ExecContext(ctx, string(body)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}

	const tenant = "t1"
	insertGW := func(name, kind, provider, model, voice, options string, isDefault int) {
		t.Helper()
		if _, err := sqldb.ExecContext(ctx,
			`INSERT INTO model_gateways(tenant_id,name,kind,provider,base_url,encrypted_creds,model,voice,is_default,enabled,options)
			 VALUES(?,?,?,?,?,?,?,?,?,1,?)`,
			tenant, name, kind, provider, "https://api.example.com", []byte("x"), model, voice, isDefault, options); err != nil {
			t.Fatalf("seed gateway %s: %v", name, err)
		}
	}
	insertGW("sf", "tts", "siliconflow", "FunAudioLLM/CosyVoice2-0.5B", "", "{}", 1)
	insertGW("old-oai", "tts", "openai_compatible", "cosy", "v", "{}", 0)
	insertGW("local", "tts", "cosyvoice", "Fun-CosyVoice3-0.5B", "", "{}", 0)
	insertGW("asr-sf", "asr", "siliconflow", "FunAudioLLM/SenseVoiceSmall", "", "{}", 1)
	insertGW("llm-sf", "llm", "siliconflow", "Qwen/Qwen2.5-7B-Instruct", "", "{}", 1)

	for _, row := range []struct{ id, gateway, protocol string }{
		{"c-empty", "", ""},
		{"c-legacy", "legacy", "siliconflow"},
		{"c-noproto", "old-oai", ""},
	} {
		if _, err := sqldb.ExecContext(ctx,
			`INSERT INTO voice_clones(id,tenant_id,owner_user_id,name,model,gateway_name,protocol)
			 VALUES(?,?,?,?,?,?,?)`,
			row.id, tenant, "u1", row.id, "m", row.gateway, row.protocol); err != nil {
			t.Fatalf("seed clone %s: %v", row.id, err)
		}
	}

	body, err := fs.ReadFile(fsys, "0028_unify_custom_http_gateways.sql")
	if err != nil {
		t.Fatalf("read 0028: %v", err)
	}
	if _, err := sqldb.ExecContext(ctx, string(body)); err != nil {
		t.Fatalf("apply 0028: %v", err)
	}

	gw := func(name, kind string) (provider, voice, options string) {
		t.Helper()
		if err := sqldb.QueryRowContext(ctx,
			`SELECT provider, voice, options FROM model_gateways WHERE tenant_id=? AND name=? AND kind=?`,
			tenant, name, kind).Scan(&provider, &voice, &options); err != nil {
			t.Fatalf("read gateway %s/%s: %v", name, kind, err)
		}
		return
	}
	provider, voice, options := gw("sf", "tts")
	if provider != "custom_http" || voice != "FunAudioLLM/CosyVoice2-0.5B:alex" {
		t.Fatalf("sf = provider %q voice %q", provider, voice)
	}
	var sfOpts map[string]any
	if err := json.Unmarshal([]byte(options), &sfOpts); err != nil {
		t.Fatalf("sf options invalid json: %v (%s)", err, options)
	}
	if sfOpts["path"] != "/v1/audio/speech" || sfOpts["clonePath"] != "/v1/uploads/audio/voice" || sfOpts["cloneResponsePath"] != "uri" {
		t.Fatalf("sf options = %v", sfOpts)
	}
	if !strings.Contains(sfOpts["requestTemplate"].(string), "{{speed}}") {
		t.Fatalf("sf requestTemplate missing speed: %v", sfOpts["requestTemplate"])
	}

	provider, _, options = gw("old-oai", "tts")
	if provider != "custom_http" || strings.Contains(options, "clonePath") {
		t.Fatalf("old-oai = provider %q options %s", provider, options)
	}
	provider, _, options = gw("asr-sf", "asr")
	if provider != "custom_http" || !strings.Contains(options, `"requestFormat":"multipart"`) || !strings.Contains(options, `"responsePath":"text"`) {
		t.Fatalf("asr-sf = provider %q options %s", provider, options)
	}
	if provider, _, options := gw("llm-sf", "llm"); provider != "siliconflow" || options != "{}" {
		t.Fatalf("llm-sf should be untouched: provider %q options %s", provider, options)
	}
	if provider, _, options := gw("local", "tts"); provider != "cosyvoice" || options != "{}" {
		t.Fatalf("local cosyvoice should be untouched: provider %q options %s", provider, options)
	}

	for _, want := range []struct{ id, gateway, protocol string }{
		{"c-empty", "sf", "custom_http"},
		{"c-legacy", "legacy", "custom_http"},
		{"c-noproto", "old-oai", "custom_http"},
	} {
		var gatewayName, protocol string
		if err := sqldb.QueryRowContext(ctx,
			`SELECT gateway_name, protocol FROM voice_clones WHERE tenant_id=? AND id=?`,
			tenant, want.id).Scan(&gatewayName, &protocol); err != nil {
			t.Fatalf("read clone %s: %v", want.id, err)
		}
		if gatewayName != want.gateway || protocol != want.protocol {
			t.Errorf("clone %s = (%q,%q) want (%q,%q)", want.id, gatewayName, protocol, want.gateway, want.protocol)
		}
	}
}

// TestSQLiteMigrationsAvoidNonConstantAddColumnDefaults 扫描内嵌 SQLite 迁移，
// 确保 ADD COLUMN 不使用非恒定默认值（如 strftime(...)/now()）。
func TestSQLiteMigrationsAvoidNonConstantAddColumnDefaults(t *testing.T) {
	fsys, err := migrations.SQLite()
	if err != nil {
		t.Fatalf("sqlite fs: %v", err)
	}
	names, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	for _, name := range names {
		body, err := fs.ReadFile(fsys, name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		// 按语句粗略切分（迁移书写规范：语句以分号结尾）。
		for _, stmt := range strings.Split(string(body), ";") {
			if nonConstantAddColumnRe.MatchString(stmt) {
				t.Errorf("%s: ALTER TABLE ADD COLUMN 不允许非恒定默认值（SQLite 在非空表上会失败）；请改为可空列 + UPDATE 回填：\n%s",
					name, strings.TrimSpace(stmt))
			}
		}
	}
}
