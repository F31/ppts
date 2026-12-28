package api

import (
	"context"
	"errors"
	"net/http"

	"connectrpc.com/connect"
	"github.com/F31/ppts/internal/audit"
	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/membership"
	"github.com/F31/ppts/internal/pipeline"
	"github.com/F31/ppts/internal/project"
)

// projectACLCfg 将「项目可见性 = owner 或协作者（admin 旁路记审计）」统一应用到任务、
// 播放清单、导出与成品接口。projects 或 members 为 nil（未配置成员体系的测试/私有桩）时
// 不做项目级过滤，与 requireRole 的 nil-reader 语义一致；生产装配两者均非 nil。
type projectACLCfg struct {
	projects project.ProjectStore
	members  membership.Reader
	recorder audit.Recorder
}

func firstProjectACL(cfgs []projectACLCfg) projectACLCfg {
	if len(cfgs) > 0 {
		return cfgs[0]
	}
	return projectACLCfg{}
}

func (c projectACLCfg) enabled() bool { return c.projects != nil && c.members != nil }

func (c projectACLCfg) accessUser(ctx context.Context, p Principal) string {
	if !c.enabled() || isTenantAdmin(ctx, c.members) {
		return ""
	}
	return p.UserID
}

func (c projectACLCfg) authorize(ctx context.Context, projectID string) (*project.Project, error) {
	if !c.enabled() {
		return nil, nil
	}
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	proj, override, err := resolveProject(ctx, c.projects, c.members, p.TenantID, p.UserID, projectID)
	if err != nil {
		if errors.Is(err, project.ErrInvalidProjectID) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid project_id"))
		}
		if errors.Is(err, project.ErrProjectNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("project not found"))
		}
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to load project"))
	}
	if override {
		recordAdminOverride(ctx, c.recorder, "project.admin_override_access", projectID, map[string]any{"surface": "project_acl"})
	}
	return proj, nil
}

func (c projectACLCfg) authorizeHTTP(w http.ResponseWriter, r *http.Request, projectID string) bool {
	if _, err := c.authorize(r.Context(), projectID); err != nil {
		writeConnectError(w, err)
		return false
	}
	return true
}

// filterJobs 过滤任务切片：对同一请求内重复出现的 projectId 只查一次权限。
// 对无 SQL 级 ListAccessible 的测试桩回退用。
func (c projectACLCfg) filterJobs(ctx context.Context, jobs []*pipeline.Job) []*pipeline.Job {
	if !c.enabled() || len(jobs) == 0 {
		return jobs
	}
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil
	}
	allowed := make(map[string]bool)
	out := make([]*pipeline.Job, 0, len(jobs))
	for _, j := range jobs {
		if j == nil {
			continue
		}
		ok, seen := allowed[j.ProjectID]
		if !seen {
			_, _, e := resolveProject(ctx, c.projects, c.members, p.TenantID, p.UserID, j.ProjectID)
			ok = e == nil
			allowed[j.ProjectID] = ok
		}
		if ok {
			out = append(out, j)
		}
	}
	return out
}

func (c projectACLCfg) projectName(ctx context.Context, p Principal, projectID string, cache map[string]string) string {
	if c.projects == nil || projectID == "" {
		return ""
	}
	if name, ok := cache[projectID]; ok {
		return name
	}
	name := ""
	if proj, err := c.projects.GetProject(ctx, p.TenantID, "", projectID); err == nil && proj != nil {
		name = proj.Title
	}
	cache[projectID] = name
	return name
}

type accessibleJobLister interface {
	ListAccessible(ctx context.Context, tenantID, projectID, state, cursor string, pageSize int, accessUser string) ([]*pipeline.Job, string, error)
}

type accessiblePhaseCounter interface {
	PhaseCountsAccessible(ctx context.Context, tenantID, projectID, accessUser string) (map[string]int, error)
}

func authorizeJobByID(ctx context.Context, acl projectACLCfg, jobs JobStore, jobID string) error {
	if !acl.enabled() {
		return nil
	}
	p, err := requirePrincipal(ctx)
	if err != nil {
		return err
	}
	job, err := jobs.Get(ctx, jobID, p.TenantID)
	if err != nil {
		return jobError(err)
	}
	if job == nil {
		return connect.NewError(connect.CodeNotFound, errors.New("job not found"))
	}
	_, err = acl.authorize(ctx, job.ProjectID)
	return err
}

func manifestSignError(err error) error {
	if errors.Is(err, objectstore.ErrOperationNotSupported) {
		return connect.NewError(connect.CodeFailedPrecondition,
			errors.New("envelope encryption does not support direct signed URLs; enable a server download proxy"))
	}
	return connect.NewError(connect.CodeInternal, errors.New("failed to sign resource URL"))
}

type objectStatStatter interface {
	Stat(ctx context.Context, key objectstore.ObjectKey) (objectstore.ObjectMeta, error)
}
