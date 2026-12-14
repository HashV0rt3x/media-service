package admin

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"media-service/internal/db"
)

// User management. Rules (all enforced here on the server):
//   - a tenant_admin sees and manages only users of their own tenant and can only give tenant
//     roles; a platform_admin manages everyone;
//   - nobody changes their own role, disables themselves or resets their own 2FA here;
//   - the last active platform_admin and the last active tenant_admin of a tenant cannot be
//     demoted or disabled (checked under row locks);
//   - admins never see or set another user's password: new users get a single-use invite link
//     (48 h) and set their own password, then must enrol 2FA.

var emailRe = regexp.MustCompile(`^[^@\s]{1,64}@[^@\s]{1,189}\.[^@\s]{2,63}$`)

// errLastAdmin: the change would leave a tenant (or the platform) without an active admin.
var errLastAdmin = errors.New("last active admin")

type inviteInfo struct {
	Email   string
	Link    string
	Expires time.Time
}

type usersView struct {
	Users      []db.ListUsersRow
	Tenants    []db.AdminTenantStatsRow
	Roles      []string // roles the current user may assign
	Platform   bool     // the current user is a platform_admin (tenant column, tenant choice)
	TenantName string   // the tenant of a tenant admin (page header)
	NewInvite  *inviteInfo
	Form       struct{ Email, Name, Role, TenantID string }
}

func (s *Server) assignableRoles(r *http.Request) []string {
	if s.scope(r) == nil {
		return AllRoles
	}
	return TenantRoles
}

func (s *Server) usersData(r *http.Request) (usersView, error) {
	scope := s.scope(r)
	v := usersView{Roles: s.assignableRoles(r), Platform: scope == nil}
	var err error
	if v.Users, err = s.q.ListUsers(r.Context(), scope); err != nil {
		return v, err
	}
	if v.Tenants, err = s.q.AdminTenantStats(r.Context(), scope); err != nil {
		return v, err
	}
	if scope != nil && len(v.Tenants) > 0 {
		v.TenantName = v.Tenants[0].Name
	}
	return v, nil
}

func (s *Server) usersPage(w http.ResponseWriter, r *http.Request) {
	v, err := s.usersData(r)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	pd := s.base(r, "users", "nav.users")
	pd.Data = v
	s.render(w, r, http.StatusOK, "users", pd)
}

// newInvite creates a fresh single-use link for a pending user (older links stop working).
func (s *Server) newInvite(ctx context.Context, q *db.Queries, userID string, by *string) (string, time.Time, error) {
	tok := randomToken()
	exp := s.Now().Add(s.Config.InviteTTL)
	if err := q.RevokeInvites(ctx, userID); err != nil {
		return "", exp, err
	}
	if _, err := q.CreateInvite(ctx, db.CreateInviteParams{AdminID: userID, TokenHash: hashToken(tok), CreatedBy: by, ExpiresAt: exp}); err != nil {
		return "", exp, err
	}
	return tok, exp, nil
}

// inviteLink puts the token in the URL fragment: browsers never send it to a server, so it does
// not end up in access logs, proxies or Referer headers. The invite page posts it with the form.
func (s *Server) inviteLink(tok string) string {
	return s.Config.PublicURL + "/admin/invite#" + tok
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	actor := s.actor(r)
	scope := s.scope(r)
	email := strings.ToLower(strings.TrimSpace(r.PostFormValue("email")))
	name := strings.TrimSpace(r.PostFormValue("name"))
	role := r.PostFormValue("role")
	fail := func(key string) {
		v, err := s.usersData(r)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		v.Form.Email, v.Form.Name, v.Form.Role, v.Form.TenantID = email, name, role, r.PostFormValue("tenant_id")
		pd := s.base(r, "users", "nav.users")
		pd.Msg, pd.MsgErr = key, true
		pd.Data = v
		s.render(w, r, http.StatusBadRequest, "users", pd)
	}
	if !emailRe.MatchString(email) || len(email) > 254 || len(name) > 200 || !validRole(role) {
		fail("err.invalid")
		return
	}
	var tenantID *string
	switch role {
	case RolePlatformAdmin:
		if scope != nil { // only a platform_admin creates platform admins
			s.audit(r, actor, "", "user.create", "admin", "", map[string]any{"email": email, "role": role, "error": "forbidden role"}, false)
			s.errorPage(w, r, http.StatusForbidden, "err.forbidden")
			return
		}
	default:
		tid, ok := tenantFor(scope, r.PostFormValue("tenant_id"))
		if _, err := s.q.GetTenant(r.Context(), tid); !ok || err != nil {
			fail("err.invalid")
			return
		}
		tenantID = &tid
	}
	var tok string
	var exp time.Time
	var created db.Admin
	err := db.InTx(r.Context(), s.Pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var err error
		created, err = q.CreateAdmin(r.Context(), db.CreateAdminParams{Email: email, Name: name, Role: role, TenantID: tenantID,
			Require2fa: true, InvitedBy: &actor.ID})
		if err != nil {
			return err
		}
		tok, exp, err = s.newInvite(r.Context(), q, created.ID, &actor.ID)
		return err
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		fail("err.email_taken")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.auditT(r, tenantID, actor, "", "user.create", "admin", created.ID, map[string]any{"email": email, "role": role}, true)
	v, err := s.usersData(r)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	v.NewInvite = &inviteInfo{Email: email, Link: s.inviteLink(tok), Expires: exp}
	pd := s.base(r, "users", "nav.users")
	pd.Msg = "ok.user_invited"
	pd.Data = v
	s.render(w, r, http.StatusOK, "users", pd) // not a redirect: the link is shown only once
}

// targetUser loads the user in the URL if it is inside the current user's scope (404 otherwise).
func (s *Server) targetUser(w http.ResponseWriter, r *http.Request) (db.Admin, bool) {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		s.notFound(w, r)
		return db.Admin{}, false
	}
	a, err := s.q.GetAdmin(r.Context(), id)
	if err != nil {
		s.notFound(w, r)
		return db.Admin{}, false
	}
	if scope := s.scope(r); scope != nil && (a.TenantID == nil || *a.TenantID != *scope) {
		s.notFound(w, r)
		return db.Admin{}, false
	}
	return a, true
}

type userView struct {
	User       db.Admin
	TenantName string
	Status     string // active | invited | invite_expired | disabled
	InviteExp  *time.Time
	Self       bool
	Roles      []string // roles this user can be changed to
	NewInvite  *inviteInfo
}

func (s *Server) userData(r *http.Request, a db.Admin) (userView, error) {
	actor := s.actor(r)
	v := userView{User: a, Self: actor.ID == a.ID}
	if a.TenantID != nil {
		if t, err := s.q.GetTenant(r.Context(), *a.TenantID); err == nil {
			v.TenantName = t.Name
		}
		v.Roles = TenantRoles // role changes stay within the tenant; platform ↔ tenant needs a new user
	}
	users, err := s.q.ListUsers(r.Context(), a.TenantID)
	if err != nil {
		return v, err
	}
	for _, u := range users {
		if u.ID == a.ID {
			v.InviteExp = u.InviteExpiresAt
		}
	}
	v.Status = userStatus(a.DisabledAt != nil, a.PasswordHash != nil, v.InviteExp, s.Now())
	return v, nil
}

func userStatus(disabled, accepted bool, inviteExp *time.Time, now time.Time) string {
	switch {
	case disabled:
		return "disabled"
	case accepted:
		return "active"
	case inviteExp != nil && inviteExp.After(now):
		return "invited"
	default:
		return "invite_expired"
	}
}

func (s *Server) userPage(w http.ResponseWriter, r *http.Request) {
	a, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	v, err := s.userData(r, a)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	pd := s.base(r, "users", "nav.users")
	pd.Data = v
	s.render(w, r, http.StatusOK, "user", pd)
}

// lastActive reports whether a is the only active user with its role in its scope. It locks
// those rows, so it must run inside the transaction that makes the change.
func lastActive(ctx context.Context, q *db.Queries, a db.Admin) (bool, error) {
	if a.DisabledAt != nil || a.PasswordHash == nil || (a.Role != RolePlatformAdmin && a.Role != RoleTenantAdmin) {
		return false, nil // not an active admin: removing it changes nothing
	}
	ids, err := q.LockActiveAdmins(ctx, db.LockActiveAdminsParams{Role: a.Role, TenantID: a.TenantID})
	return len(ids) <= 1, err
}

// userAction runs a change on a user inside a transaction after the shared checks.
func (s *Server) userAction(w http.ResponseWriter, r *http.Request, action string, guardLast bool,
	change func(ctx context.Context, q *db.Queries, a db.Admin) (map[string]any, error)) {
	a, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	actor := s.actor(r)
	back := "/admin/users/" + a.ID
	if actor.ID == a.ID { // own role / disable / 2FA reset are never done here
		s.auditT(r, a.TenantID, actor, "", action, "admin", a.ID, map[string]any{"error": "self"}, false)
		redirect(w, r, back, "err.self")
		return
	}
	var details map[string]any
	err := db.InTx(r.Context(), s.Pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if guardLast {
			last, err := lastActive(r.Context(), q, a)
			if err != nil {
				return err
			}
			if last {
				return errLastAdmin
			}
		}
		var err error
		details, err = change(r.Context(), q, a)
		return err
	})
	switch {
	case errors.Is(err, errLastAdmin):
		s.auditT(r, a.TenantID, actor, "", action, "admin", a.ID, map[string]any{"error": "last active admin"}, false)
		redirect(w, r, back, "err.last_admin")
	case errors.Is(err, errInvalidChange):
		redirect(w, r, back, "err.invalid")
	case err != nil:
		s.internal(w, r, err)
	default:
		if details[uploadsRevokedKey] == true {
			s.stopUploads(r.Context(), a.ID)
		}
		s.auditT(r, a.TenantID, actor, "", action, "admin", a.ID, details, true)
		redirect(w, r, back, "ok.saved")
	}
}

var errInvalidChange = errors.New("invalid change")

// uploadsRevokedKey in a userAction's details (recorded in the audit log) means the change
// revoked the user's upload tokens; userAction then stops their uploads in flight.
const uploadsRevokedKey = "uploads_revoked"

// revokeIn revokes a's upload tokens inside a userAction transaction and records it in details.
func (s *Server) revokeIn(ctx context.Context, q *db.Queries, a db.Admin, details map[string]any) (map[string]any, error) {
	if err := s.revokeUploadTokens(ctx, q, a.ID); err != nil {
		return nil, err
	}
	details[uploadsRevokedKey] = true
	return details, nil
}

// changeRole changes a tenant user's role within the tenant. The last-admin guard only bites when
// the target is the tenant's last active tenant_admin (lastActive is false for other roles).
func (s *Server) changeRole(w http.ResponseWriter, r *http.Request) {
	role := r.PostFormValue("role")
	s.userAction(w, r, "user.role", true, func(ctx context.Context, q *db.Queries, a db.Admin) (map[string]any, error) {
		// Only tenant roles, only within the user's tenant (the DB CHECK also forbids a tenant
		// user becoming platform_admin without dropping the tenant).
		if !isTenantRole(role) || !isTenantRole(a.Role) {
			return nil, errInvalidChange
		}
		if role == a.Role {
			return map[string]any{"role": role}, nil
		}
		if err := q.SetAdminRole(ctx, db.SetAdminRoleParams{ID: a.ID, Role: role}); err != nil {
			return nil, err
		}
		details := map[string]any{"from": a.Role, "to": role}
		if !rolePerms[role][permUpload] { // downgraded to a role that cannot upload
			return s.revokeIn(ctx, q, a, details)
		}
		return details, nil
	})
}

func (s *Server) disableUser(w http.ResponseWriter, r *http.Request) {
	s.userAction(w, r, "user.disable", true, func(ctx context.Context, q *db.Queries, a db.Admin) (map[string]any, error) {
		if err := q.SetAdminDisabled(ctx, db.SetAdminDisabledParams{ID: a.ID, Disabled: true}); err != nil {
			return nil, err
		}
		if err := q.RevokeInvites(ctx, a.ID); err != nil {
			return nil, err
		}
		if err := q.DeleteAdminSessionsForAdmin(ctx, a.ID); err != nil {
			return nil, err
		}
		return s.revokeIn(ctx, q, a, map[string]any{"email": a.Email})
	})
}

func (s *Server) enableUser(w http.ResponseWriter, r *http.Request) {
	s.userAction(w, r, "user.enable", false, func(ctx context.Context, q *db.Queries, a db.Admin) (map[string]any, error) {
		return map[string]any{"email": a.Email}, q.SetAdminDisabled(ctx, db.SetAdminDisabledParams{ID: a.ID, Disabled: false})
	})
}

func (s *Server) resetUser2FA(w http.ResponseWriter, r *http.Request) {
	s.userAction(w, r, "user.2fa_reset", false, func(ctx context.Context, q *db.Queries, a db.Admin) (map[string]any, error) {
		if err := q.ResetAdminTOTP(ctx, a.ID); err != nil {
			return nil, err
		}
		// Signed-in sessions end (and with them the user's uploads); at the next sign-in the
		// user must enrol again (require_2fa).
		if err := q.DeleteAdminSessionsForAdmin(ctx, a.ID); err != nil {
			return nil, err
		}
		return s.revokeIn(ctx, q, a, map[string]any{"email": a.Email})
	})
}

// reinviteUser issues a new link for a user who has not accepted yet (the old link dies).
func (s *Server) reinviteUser(w http.ResponseWriter, r *http.Request) {
	a, ok := s.targetUser(w, r)
	if !ok {
		return
	}
	actor := s.actor(r)
	if a.PasswordHash != nil || a.DisabledAt != nil {
		redirect(w, r, "/admin/users/"+a.ID, "err.state")
		return
	}
	var tok string
	var exp time.Time
	err := db.InTx(r.Context(), s.Pool, func(tx pgx.Tx) error {
		var err error
		tok, exp, err = s.newInvite(r.Context(), s.q.WithTx(tx), a.ID, &actor.ID)
		return err
	})
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.auditT(r, a.TenantID, actor, "", "user.invite", "admin", a.ID, map[string]any{"email": a.Email}, true)
	v, err := s.userData(r, a)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	v.NewInvite = &inviteInfo{Email: a.Email, Link: s.inviteLink(tok), Expires: exp}
	pd := s.base(r, "users", "nav.users")
	pd.Msg = "ok.user_invited"
	pd.Data = v
	s.render(w, r, http.StatusOK, "user", pd)
}

// ---- invite acceptance (anonymous) ------------------------------------------------------------

type inviteView struct {
	CSRF  string
	Error string
	Token string // sent back after a refusal that leaves the link valid, so the form can be sent again
}

func (s *Server) invitePage(w http.ResponseWriter, r *http.Request) {
	pd := s.base(r, "", "invite.title")
	pd.Data = inviteView{CSRF: s.loginCSRF(s.preToken(w, r))}
	s.render(w, r, http.StatusOK, "invite", pd)
}

// inviteFailed shows the form again with the error. With keepToken the posted token, when well
// formed, goes back into the form: the link arrived in the URL fragment, which the page has already
// dropped from the address bar, so without it the next try could only fail.
func (s *Server) inviteFailed(w http.ResponseWriter, r *http.Request, status int, key string, keepToken bool) {
	pd := s.base(r, "", "invite.title")
	v := inviteView{CSRF: s.loginCSRF(s.preToken(w, r)), Error: key}
	if tok := r.PostFormValue("token"); keepToken && wellFormedToken(tok) {
		v.Token = tok
	}
	pd.Data = v
	s.render(w, r, status, "invite", pd)
}

// wellFormedToken: what randomToken makes, 32 bytes as base64url without padding (43 characters).
func wellFormedToken(tok string) bool {
	if len(tok) != 43 {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(tok)
	return err == nil
}

var errInviteInvalid = errors.New("invite invalid")

// randomToken is 32 random bytes, base64url without padding (43 characters).
func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand failing is unrecoverable
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *Server) inviteSubmit(w http.ResponseWriter, r *http.Request) {
	if !s.validLoginCSRF(r) {
		s.inviteFailed(w, r, http.StatusForbidden, "err.csrf", true) // e.g. the form stood open too long
		return
	}
	if s.throttled(w, r) {
		return
	}
	tok := r.PostFormValue("token")
	pw := r.PostFormValue("password")
	if !wellFormedToken(tok) {
		s.audit(r, nil, "", "invite.accept", "invite", "", map[string]any{"error": "malformed token"}, false)
		s.inviteFailed(w, r, http.StatusBadRequest, "invite.err_invalid", false)
		return
	}
	// The password is checked before the invite is used, so a rejected password keeps the link valid.
	if CheckPolicy(pw) != nil || pw != r.PostFormValue("confirm") {
		s.inviteFailed(w, r, http.StatusBadRequest, "invite.err_password", true)
		return
	}
	h, err := HashPassword(pw)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	var a db.Admin
	err = db.InTx(r.Context(), s.Pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		id, err := q.UseInvite(r.Context(), db.UseInviteParams{TokenHash: hashToken(tok), Now: s.Now()})
		if errors.Is(err, pgx.ErrNoRows) {
			return errInviteInvalid // unknown, used or expired
		}
		if err != nil {
			return err
		}
		if a, err = q.GetAdmin(r.Context(), id); err != nil {
			return err
		}
		if a.DisabledAt != nil || a.PasswordHash != nil || !validAccount(&a) {
			return errInviteInvalid
		}
		if err := q.SetAdminPassword(r.Context(), db.SetAdminPasswordParams{ID: a.ID, PasswordHash: &h}); err != nil {
			return err
		}
		a.PasswordHash = &h
		return q.RevokeInvites(r.Context(), a.ID)
	})
	if errors.Is(err, errInviteInvalid) {
		var who *db.Admin
		if a.ID != "" {
			who = &a
		}
		s.audit(r, who, "", "invite.accept", "invite", "", map[string]any{"error": "invalid, used, expired or disabled"}, false)
		s.inviteFailed(w, r, http.StatusBadRequest, "invite.err_invalid", false)
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.audit(r, &a, "", "invite.accept", "admin", a.ID, nil, true)
	if err := s.q.RecordAdminLoginSuccess(r.Context(), a.ID); err != nil {
		s.internal(w, r, err)
		return
	}
	if err := s.newSession(w, r, a, false); err != nil {
		s.internal(w, r, err)
		return
	}
	clearCookie(w, preCookie)
	// require_2fa is set: until TOTP is enrolled only the account page is reachable.
	redirect(w, r, "/admin/account", "ok.invite_accepted")
}
