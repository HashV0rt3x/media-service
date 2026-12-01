package admin

import (
	"net/http"

	"media-service/internal/db"
)

// Roles (admins.role; the database enforces that only platform_admin has no tenant).
const (
	RolePlatformAdmin = "platform_admin"
	RoleTenantAdmin   = "tenant_admin"
	RoleTenantEditor  = "tenant_editor"
	RoleTenantViewer  = "tenant_viewer"
)

// TenantRoles are the roles of users that belong to a tenant.
var TenantRoles = []string{RoleTenantAdmin, RoleTenantEditor, RoleTenantViewer}

// AllRoles in display order.
var AllRoles = []string{RolePlatformAdmin, RoleTenantAdmin, RoleTenantEditor, RoleTenantViewer}

func validRole(r string) bool {
	for _, v := range AllRoles {
		if v == r {
			return true
		}
	}
	return false
}

func isTenantRole(r string) bool { return r != RolePlatformAdmin && validRole(r) }

// perm is a permission checked on the server for every route (see Handler). Menu items and
// buttons are hidden with the same table, but security never depends on hiding.
type perm string

const (
	permViewContent    perm = "view"     // overview, videos, video detail, folders
	permUpload         perm = "upload"   // upload page, create uploads, create folders while uploading
	permEditContent    perm = "edit"     // retry/delete videos, create/rename/move/delete folders
	permTestLinks      perm = "links"    // generate short-lived playback (test) links for a video
	permManageKeys     perm = "keys"     // API keys
	permManageWebhooks perm = "webhooks" // webhook endpoints and deliveries
	permManageUsers    perm = "users"    // users and invites (own tenant; platform: all)
	permViewAudit      perm = "audit"    // audit log (own tenant; platform: all)
	permManageTenants  perm = "tenants"  // tenants, limits, logos (platform only)
)

var rolePerms = map[string]map[perm]bool{
	RolePlatformAdmin: {permViewContent: true, permUpload: true, permEditContent: true, permTestLinks: true,
		permManageKeys: true, permManageWebhooks: true, permManageUsers: true, permViewAudit: true, permManageTenants: true},
	RoleTenantAdmin: {permViewContent: true, permUpload: true, permEditContent: true, permTestLinks: true,
		permManageKeys: true, permManageWebhooks: true, permManageUsers: true, permViewAudit: true},
	RoleTenantEditor: {permViewContent: true, permUpload: true, permEditContent: true, permTestLinks: true},
	RoleTenantViewer: {permViewContent: true},
}

// validAccount rejects rows that break the role/tenant invariant (defence in depth next to the
// database CHECK): such an account gets no session at all.
func validAccount(a *db.Admin) bool {
	if a.Role == RolePlatformAdmin {
		return a.TenantID == nil
	}
	return isTenantRole(a.Role) && a.TenantID != nil && validID(*a.TenantID)
}

func can(a *db.Admin, p perm) bool {
	return a != nil && validAccount(a) && rolePerms[a.Role][p]
}

// scopeOf is the tenant a user is confined to: nil for platform_admin (all tenants), otherwise
// the user's own tenant. It always comes from the session's account row, never from the request.
func scopeOf(a *db.Admin) *string {
	if a.Role == RolePlatformAdmin {
		return nil
	}
	t := *a.TenantID
	return &t
}

// scope returns the current user's tenant scope (see scopeOf).
func (s *Server) scope(r *http.Request) *string {
	sess, ok := sessionFrom(r.Context())
	if !ok {
		impossible := "00000000-0000-0000-0000-000000000000" // never matches: fail closed
		return &impossible
	}
	return scopeOf(&sess.Admin)
}

// inScope reports whether an object of tenantID is visible in scope.
func inScope(scope *string, tenantID string) bool { return scope == nil || *scope == tenantID }

// tenantFor picks the tenant a write applies to: tenant users always act in their own tenant
// (whatever the form says); only a platform_admin may choose one.
func tenantFor(scope *string, requested string) (string, bool) {
	if scope != nil {
		return *scope, true
	}
	return requested, validID(requested)
}

// require is the per-route permission check (403 for a signed-in user without the permission).
func (s *Server) require(p perm) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sess, ok := sessionFrom(r.Context())
			if !ok || !can(&sess.Admin, p) {
				if ok {
					s.audit(r, &sess.Admin, "", "access.denied", "route", r.Method+" "+r.URL.Path, map[string]any{"perm": string(p)}, false)
				}
				s.errorPage(w, r, http.StatusForbidden, "err.forbidden")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// notFound is the answer for objects outside the user's tenant: the same as a missing object,
// so other tenants' IDs cannot be probed.
func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	s.errorPage(w, r, http.StatusNotFound, "err.not_found")
}

// permNames is the permission set of the current user for templates (hiding only).
func permNames(a *db.Admin) map[string]bool {
	m := map[string]bool{}
	if a == nil {
		return m
	}
	for p := range rolePerms[a.Role] {
		m[string(p)] = can(a, p)
	}
	return m
}
