package pipeline

import "strconv"

// SupportsJobAccessFilter 标记 PGStore 的 ListPage 原生支持 JobFilter.AccessUser。
func (s *PGStore) SupportsJobAccessFilter() bool { return true }

// SupportsJobAccessFilter 标记 SQLiteStore 的 ListPage 原生支持 JobFilter.AccessUser。
func (s *SQLiteStore) SupportsJobAccessFilter() bool { return true }

// jobAccessWherePG appends project-level ACL filtering (owner or collaborator) using
// PostgreSQL numbered placeholders. $1 is tenantID; accessUser == "" means unrestricted.
// Must be appended after all fixed WHERE predicates and before the LIMIT arg.
func jobAccessWherePG(where string, args []any, accessUser string) (string, []any) {
	if accessUser == "" {
		return where, args
	}
	args = append(args, accessUser)
	u := "$" + strconv.Itoa(len(args))
	return where + " AND EXISTS (SELECT 1 FROM projects p WHERE p.tenant_id = $1 AND p.id = jobs.project_id" +
		" AND (p.owner_user = " + u + " OR EXISTS (SELECT 1 FROM project_collaborators pc" +
		" WHERE pc.tenant_id = $1 AND pc.project_id = p.id AND pc.user_id = " + u + ")))", args
}

// jobAccessWhereSQLite is the SQLite anonymous-? counterpart: placeholders and args are
// appended together, so it must run after all fixed predicates and before the LIMIT arg.
func jobAccessWhereSQLite(where string, args []any, tenantID, accessUser string) (string, []any) {
	if accessUser == "" {
		return where, args
	}
	args = append(args, tenantID, accessUser, tenantID, accessUser)
	return where + " AND EXISTS (SELECT 1 FROM projects p WHERE p.tenant_id = ? AND p.id = jobs.project_id" +
		" AND (p.owner_user = ? OR EXISTS (SELECT 1 FROM project_collaborators pc" +
		" WHERE pc.tenant_id = ? AND pc.project_id = p.id AND pc.user_id = ?)))", args
}
