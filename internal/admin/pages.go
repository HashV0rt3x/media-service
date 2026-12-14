package admin

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/lang"
	"media-service/internal/logx"
	"media-service/internal/storage"
	"media-service/internal/tenant"
	"media-service/internal/video"
)

func itoa(n int) string         { return strconv.Itoa(n) }
func urlEscape(s string) string { return url.QueryEscape(s) }

// constEq compares secrets in constant time; empty never matches.
func constEq(a, b string) bool {
	return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func validID(id string) bool { return uuidRe.MatchString(id) }

func (s *Server) internal(w http.ResponseWriter, r *http.Request, err error) {
	logx.From(r.Context()).Error("admin request failed", "path", r.URL.Path, "err", err)
	s.errorPage(w, r, http.StatusInternalServerError, "err.internal")
}

// ---- overview -------------------------------------------------------------------------------

type queueRow struct {
	Queue, State string
	N            int64
}

type overviewView struct {
	Statuses      []db.AdminVideoStatusCountsRow
	Total         int64
	Ready         int64 // ready videos, with every rendition or not yet
	Failures24h   int64
	Recent        []db.AdminRecentFailuresRow // failed in the last 24 h, newest first (a few)
	Working       []db.AdminSearchVideosRow   // being transcoded, newest first (a few)
	Waiting       []db.AdminSearchVideosRow   // uploaded and waiting for a worker, or still uploading (a few)
	Activity      []db.AdminAuditLog          // the newest audit entries; nil without the audit permission
	Queue         []queueRow
	QueueWaiting  int64
	QueueRunning  int64
	QueueLater    int64 // retryable or scheduled: they run later
	SourceBytes   int64
	HLSBytes      int64
	GrafanaURL    string
	Tenants       int
	ActiveAPIKeys int64
	TenantName    string    // the tenant of a tenant user (page header); "" for a platform admin
	Now           time.Time // the day in the page header
}

// Lists on the overview stay short: the Videos and Audit pages have the rest.
const (
	overviewWorking  = 5
	overviewWaiting  = 3
	overviewFailures = 5
	overviewActivity = 6
)

func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	sess, _ := sessionFrom(r.Context())
	v, err := s.overviewData(r.Context(), s.scope(r), can(&sess.Admin, permViewAudit))
	if err != nil {
		s.internal(w, r, err)
		return
	}
	pd := s.base(r, "overview", "nav.overview")
	pd.Data = v
	s.render(w, r, http.StatusOK, "overview", pd)
}

// overviewData collects the dashboard numbers for a scope (nil = all tenants); the newest audit
// entries only with withAudit (the user may read the audit log).
func (s *Server) overviewData(ctx context.Context, scope *string, withAudit bool) (overviewView, error) {
	v := overviewView{GrafanaURL: strings.TrimRight(s.Config.GrafanaURL, "/"), Now: s.Now()}
	var err error
	if v.Statuses, err = s.q.AdminVideoStatusCounts(ctx, scope); err != nil {
		return v, err
	}
	byStatus := map[string]int64{}
	for _, st := range v.Statuses {
		v.Total += st.N
		byStatus[st.Status] += st.N
	}
	v.Ready = byStatus["ready"]
	since := s.Now().Add(-24 * time.Hour)
	if v.Failures24h, err = s.q.AdminCountFailuresSince(ctx, db.AdminCountFailuresSinceParams{Since: since, TenantID: scope}); err != nil {
		return v, err
	}
	if v.Recent, err = s.q.AdminRecentFailures(ctx, db.AdminRecentFailuresParams{Since: since, TenantID: scope}); err != nil {
		return v, err
	}
	v.Recent = v.Recent[:min(len(v.Recent), overviewFailures)]
	// The newest videos in a state, asked for only when the counts above say there are some.
	newest := func(status string, n int) ([]db.AdminSearchVideosRow, error) {
		if byStatus[status] == 0 || n <= 0 {
			return nil, nil
		}
		return s.q.AdminSearchVideos(ctx, db.AdminSearchVideosParams{TenantID: scope, Status: &status, Lim: int32(n)}) // #nosec G115 -- small constants
	}
	if v.Working, err = newest("processing", overviewWorking); err != nil {
		return v, err
	}
	for _, st := range []string{"uploaded", "uploading"} {
		rows, err := newest(st, overviewWaiting-len(v.Waiting))
		if err != nil {
			return v, err
		}
		v.Waiting = append(v.Waiting, rows...)
	}
	if withAudit {
		if v.Activity, err = s.q.ListAudit(ctx, db.ListAuditParams{Lim: overviewActivity, TenantID: scope}); err != nil {
			return v, err
		}
	}
	// Jobs belong to a tenant through their video or webhook delivery; tenant users see only theirs.
	rows, err := s.Pool.Query(ctx, `SELECT j.queue, j.state::text, count(*) FROM river_job j
		LEFT JOIN videos v ON v.id::text = j.args->>'video_id'
		LEFT JOIN webhook_deliveries d ON d.id::text = j.args->>'delivery_id'
		WHERE j.state IN ('available','scheduled','running','retryable')
		  AND ($1::uuid IS NULL OR COALESCE(v.tenant_id, d.tenant_id) = $1::uuid)
		GROUP BY 1, 2 ORDER BY 1, 2`, scope)
	if err != nil {
		return v, err
	}
	for rows.Next() {
		var q queueRow
		if err := rows.Scan(&q.Queue, &q.State, &q.N); err != nil {
			rows.Close()
			return v, err
		}
		switch q.State {
		case "available":
			v.QueueWaiting += q.N
		case "running":
			v.QueueRunning += q.N
		default: // retryable, scheduled
			v.QueueLater += q.N
		}
		v.Queue = append(v.Queue, q)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return v, err
	}
	st, err := s.q.AdminStorageTotals(ctx, scope)
	if err != nil {
		return v, err
	}
	v.SourceBytes, v.HLSBytes = st.SourceBytes, st.HlsBytes
	ts, err := s.q.AdminTenantStats(ctx, scope)
	if err != nil {
		return v, err
	}
	v.Tenants = len(ts)
	for _, t := range ts {
		v.ActiveAPIKeys += t.ActiveKeys
	}
	if scope != nil && len(ts) > 0 {
		v.TenantName = ts[0].Name
	}
	return v, nil
}

// ---- tenants --------------------------------------------------------------------------------

func (s *Server) tenantsPage(w http.ResponseWriter, r *http.Request) {
	ts, err := s.q.AdminTenantStats(r.Context(), nil) // platform_admin only (route permission)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	pd := s.base(r, "tenants", "nav.tenants")
	pd.Data = ts
	s.render(w, r, http.StatusOK, "tenants", pd)
}

func parseLimits(r *http.Request) (maxUpload int64, maxDur int32, quota int64, ok bool) {
	mu, e1 := strconv.ParseFloat(r.PostFormValue("max_upload_gb"), 64)
	md, e2 := strconv.Atoi(r.PostFormValue("max_duration_min"))
	qg, e3 := strconv.ParseFloat(r.PostFormValue("quota_gb"), 64)
	if e1 != nil || e2 != nil || e3 != nil || mu <= 0 || mu > 1024 || md <= 0 || md > 24*60 || qg <= 0 || qg > 1e6 {
		return 0, 0, 0, false
	}
	return int64(mu * (1 << 30)), int32(md * 60), int64(qg * (1 << 30)), true // #nosec G115 -- bounded above
}

func splitDomains(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == ',' || r == ' ' || r == '\r' || r == '\t' })
}

func (s *Server) createTenant(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PostFormValue("name"))
	domains, derr := tenant.NormalizeDomains(splitDomains(r.PostFormValue("domains")))
	mu, md, q, ok := parseLimits(r)
	if name == "" || len(name) > 200 || derr != nil || !ok {
		redirect(w, r, "/admin/tenants", "err.invalid")
		return
	}
	t, err := s.q.CreateTenant(r.Context(), db.CreateTenantParams{Name: name, AllowedDomains: domains, MaxUploadBytes: mu, MaxDurationSeconds: md, StorageQuotaBytes: q})
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.audit(r, s.actor(r), "", "tenant.create", "tenant", t.ID, map[string]any{"name": name, "domains": domains}, true)
	redirect(w, r, "/admin/tenants/"+t.ID, "ok.created")
}

type tenantView struct {
	Tenant       db.Tenant
	Domains      string
	MaxUploadGB  string
	MaxDurMin    int32
	QuotaGB      string
	UsedBytes    int64
	VideoCount   int64
	LogoURL      string
	Positions    []string
	APIKeyCount  int64
	WebhookCount int
}

func gb(b int64) string { return strconv.FormatFloat(float64(b)/(1<<30), 'f', -1, 64) }

func (s *Server) tenantPage(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		s.errorPage(w, r, http.StatusNotFound, "err.not_found")
		return
	}
	// The tenant row itself (every setting, e.g. the compat switches), the stats only for counts.
	t, err := s.q.GetTenant(r.Context(), id) // platform_admin only (route permission)
	if errors.Is(err, pgx.ErrNoRows) {
		s.errorPage(w, r, http.StatusNotFound, "err.not_found")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	stats, err := s.q.AdminTenantStats(r.Context(), &id)
	if err != nil || len(stats) != 1 {
		s.internal(w, r, fmt.Errorf("tenant stats: %d rows: %w", len(stats), err))
		return
	}
	v := &tenantView{Tenant: t, UsedBytes: stats[0].UsedBytes, VideoCount: stats[0].VideoCount, APIKeyCount: stats[0].ActiveKeys}
	v.Domains = strings.Join(v.Tenant.AllowedDomains, "\n")
	v.MaxUploadGB = gb(v.Tenant.MaxUploadBytes)
	v.QuotaGB = gb(v.Tenant.StorageQuotaBytes)
	v.MaxDurMin = v.Tenant.MaxDurationSeconds / 60
	v.Positions = tenant.LogoPositions
	if eps, err := s.q.ListWebhookEndpoints(r.Context(), id); err == nil {
		v.WebhookCount = len(eps)
	}
	if v.Tenant.BurninLogoKey != nil {
		v.LogoURL = "/admin/tenants/" + id + "/logo.png"
	}
	pd := s.base(r, "tenants", "nav.tenants")
	pd.Data = v
	s.render(w, r, http.StatusOK, "tenant", pd)
}

func (s *Server) updateTenant(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	name := strings.TrimSpace(r.PostFormValue("name"))
	domains, derr := tenant.NormalizeDomains(splitDomains(r.PostFormValue("domains")))
	mu, md, q, ok := parseLimits(r)
	if !validID(id) || name == "" || len(name) > 200 || derr != nil || !ok {
		redirect(w, r, "/admin/tenants/"+id, "err.invalid")
		return
	}
	ctx := r.Context()
	if err := s.q.UpdateTenantName(ctx, db.UpdateTenantNameParams{ID: id, Name: name}); err != nil {
		s.internal(w, r, err)
		return
	}
	if _, err := s.q.UpdateTenantDomains(ctx, db.UpdateTenantDomainsParams{ID: id, AllowedDomains: domains}); err != nil {
		s.internal(w, r, err)
		return
	}
	if _, err := s.q.UpdateTenantLimits(ctx, db.UpdateTenantLimitsParams{ID: id, MaxUploadBytes: mu, MaxDurationSeconds: md, StorageQuotaBytes: q}); err != nil {
		s.internal(w, r, err)
		return
	}
	s.audit(r, s.actor(r), "", "tenant.update", "tenant", id, map[string]any{"name": name, "domains": domains,
		"max_upload_bytes": mu, "max_duration_seconds": md, "quota_bytes": q}, true)
	redirect(w, r, "/admin/tenants/"+id, "ok.saved")
}

func (s *Server) setLogo(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	pos := r.PostFormValue("position")
	opacity, e1 := strconv.ParseFloat(r.PostFormValue("opacity"), 64)
	scale, e2 := strconv.ParseFloat(r.PostFormValue("scale"), 64)
	f, _, ferr := r.FormFile("logo")
	if !validID(id) || !tenant.ValidPosition(pos) || e1 != nil || e2 != nil || opacity <= 0 || opacity > 1 || scale < 0.02 || scale > 0.5 || ferr != nil {
		redirect(w, r, "/admin/tenants/"+id, "err.logo")
		return
	}
	defer func() { _ = f.Close() }()
	png, hash, err := tenant.PrepareLogo(f)
	if err != nil {
		s.audit(r, s.actor(r), "", "tenant.logo.set", "tenant", id, map[string]any{"error": err.Error()}, false)
		redirect(w, r, "/admin/tenants/"+id, "err.logo")
		return
	}
	key := storage.TenantLogoKey(id, hash)
	if err := s.Store.Put(r.Context(), key, bytes.NewReader(png)); err != nil {
		s.internal(w, r, err)
		return
	}
	if _, err := s.q.SetTenantBurnin(r.Context(), db.SetTenantBurninParams{ID: id, BurninLogoKey: &key, BurninPosition: pos,
		BurninOpacity: float32(opacity), BurninScale: float32(scale)}); err != nil {
		s.internal(w, r, err)
		return
	}
	s.audit(r, s.actor(r), "", "tenant.logo.set", "tenant", id, map[string]any{"key": key, "position": pos, "opacity": opacity, "scale": scale}, true)
	redirect(w, r, "/admin/tenants/"+id, "ok.logo_set")
}

func (s *Server) clearLogo(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	t, err := s.q.GetTenant(r.Context(), id)
	if !validID(id) || err != nil {
		s.errorPage(w, r, http.StatusNotFound, "err.not_found")
		return
	}
	if _, err := s.q.SetTenantBurnin(r.Context(), db.SetTenantBurninParams{ID: id, BurninPosition: t.BurninPosition,
		BurninOpacity: t.BurninOpacity, BurninScale: t.BurninScale}); err != nil {
		s.internal(w, r, err)
		return
	}
	s.audit(r, s.actor(r), "", "tenant.logo.clear", "tenant", id, nil, true)
	redirect(w, r, "/admin/tenants/"+id, "ok.logo_cleared")
}

// tenantLogo serves the current burn-in logo for the tenant page preview.
func (s *Server) tenantLogo(w http.ResponseWriter, r *http.Request) {
	t, err := s.q.GetTenant(r.Context(), chi.URLParam(r, "id"))
	if err != nil || t.BurninLogoKey == nil {
		http.NotFound(w, r)
		return
	}
	rc, err := s.Store.Open(r.Context(), *t.BurninLogoKey)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer func() { _ = rc.Close() }()
	w.Header().Set("Content-Type", "image/png")
	_, _ = io.Copy(w, io.LimitReader(rc, 4<<20))
}

// ---- API keys -------------------------------------------------------------------------------

type apiKeysView struct {
	Keys     []db.AdminListAPIKeysRow
	Tenants  []db.AdminTenantStatsRow
	TenantID string
	NewKey   string // shown exactly once, right after creation
	NewName  string
	// Compatibility API tokens (Phase 14). The new token is shown exactly once.
	CompatTokens []db.ListCompatTokensRow
	NewCompat    string
}

// Tenant is the chosen tenant (always set for tenant users); nil when a platform admin sees all.
func (v apiKeysView) Tenant() *db.AdminTenantStatsRow { return chosenTenant(v.Tenants, v.TenantID) }

// chosenTenant is the row of id among the tenants a page offers, or nil.
func chosenTenant(tenants []db.AdminTenantStatsRow, id string) *db.AdminTenantStatsRow {
	for i := range tenants {
		if tenants[i].ID == id {
			return &tenants[i]
		}
	}
	return nil
}

func (s *Server) apiKeysData(r *http.Request, tenantID string) (apiKeysView, error) {
	scope := s.scope(r)
	if scope != nil {
		tenantID = *scope // tenant users only ever see their own keys
	}
	v := apiKeysView{TenantID: tenantID}
	var tid *string
	if validID(tenantID) {
		tid = &tenantID
	}
	var err error
	if v.Keys, err = s.q.AdminListAPIKeys(r.Context(), tid); err != nil {
		return v, err
	}
	if v.CompatTokens, err = s.q.ListCompatTokens(r.Context(), tid); err != nil {
		return v, err
	}
	v.Tenants, err = s.q.AdminTenantStats(r.Context(), scope)
	return v, err
}

func (s *Server) apiKeysPage(w http.ResponseWriter, r *http.Request) {
	v, err := s.apiKeysData(r, r.URL.Query().Get("tenant"))
	if err != nil {
		s.internal(w, r, err)
		return
	}
	pd := s.base(r, "apikeys", "nav.apikeys")
	pd.Data = v
	s.render(w, r, http.StatusOK, "apikeys", pd)
}

func (s *Server) createAPIKey(w http.ResponseWriter, r *http.Request) {
	tid, ok := tenantFor(s.scope(r), r.PostFormValue("tenant_id"))
	name := strings.TrimSpace(r.PostFormValue("name"))
	if _, err := s.q.GetTenant(r.Context(), tid); !ok || err != nil || len(name) > 100 {
		redirect(w, r, "/admin/apikeys", "err.invalid")
		return
	}
	key, prefix, hash, err := auth.NewAPIKey()
	if err != nil {
		s.internal(w, r, err)
		return
	}
	row, err := s.q.CreateAPIKey(r.Context(), db.CreateAPIKeyParams{TenantID: tid, Name: name, Prefix: prefix, KeyHash: hash})
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.auditT(r, &tid, s.actor(r), "", "apikey.create", "api_key", row.ID, map[string]any{"tenant_id": tid, "name": name, "prefix": prefix}, true)
	v, err := s.apiKeysData(r, tid)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	v.NewKey, v.NewName = key, name
	pd := s.base(r, "apikeys", "nav.apikeys")
	pd.Msg = "ok.created"
	pd.Data = v
	s.render(w, r, http.StatusOK, "apikeys", pd) // not a redirect: the key is never shown again
}

func (s *Server) revokeAPIKey(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	k, err := s.q.AdminGetAPIKey(r.Context(), id)
	if !validID(id) || err != nil || !inScope(s.scope(r), k.TenantID) {
		s.notFound(w, r)
		return
	}
	if _, err := s.q.RevokeAPIKey(r.Context(), id); err != nil {
		s.internal(w, r, err)
		return
	}
	s.auditT(r, &k.TenantID, s.actor(r), "", "apikey.revoke", "api_key", id, map[string]any{"tenant_id": k.TenantID, "prefix": k.Prefix}, true)
	redirect(w, r, "/admin/apikeys?tenant="+k.TenantID, "ok.revoked")
}

func (s *Server) createCompatToken(w http.ResponseWriter, r *http.Request) {
	tid, ok := tenantFor(s.scope(r), r.PostFormValue("tenant_id"))
	name := strings.TrimSpace(r.PostFormValue("name"))
	scopes, serr := auth.NormalizeCompatScopes(r.PostForm["scope"])
	if _, err := s.q.GetTenant(r.Context(), tid); !ok || err != nil || len(name) > 100 || serr != nil {
		redirect(w, r, "/admin/apikeys", "err.invalid")
		return
	}
	tok, hash, err := auth.NewCompatToken()
	if err != nil {
		s.internal(w, r, err)
		return
	}
	actor := s.actor(r)
	createdBy := ""
	if actor != nil {
		createdBy = actor.Email
	}
	row, err := s.q.CreateCompatToken(r.Context(), db.CreateCompatTokenParams{
		TenantID: tid, Name: name, TokenHash: hash, Scopes: scopes, CreatedBy: createdBy,
	})
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.auditT(r, &tid, actor, "", "compat_token.create", "compat_token", row.ID, map[string]any{"tenant_id": tid, "name": name, "scopes": scopes}, true)
	v, err := s.apiKeysData(r, tid)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	v.NewCompat, v.NewName = tok, name
	pd := s.base(r, "apikeys", "nav.apikeys")
	pd.Msg = "ok.created"
	pd.Data = v
	s.render(w, r, http.StatusOK, "apikeys", pd) // not a redirect: the token is never shown again
}

func (s *Server) revokeCompatToken(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		s.notFound(w, r)
		return
	}
	k, err := s.q.GetCompatToken(r.Context(), id)
	if err != nil || !inScope(s.scope(r), k.TenantID) {
		s.notFound(w, r)
		return
	}
	if _, err := s.q.RevokeCompatToken(r.Context(), id); err != nil {
		s.internal(w, r, err)
		return
	}
	s.auditT(r, &k.TenantID, s.actor(r), "", "compat_token.revoke", "compat_token", id, map[string]any{"tenant_id": k.TenantID, "name": k.Name}, true)
	redirect(w, r, "/admin/apikeys?tenant="+k.TenantID, "ok.revoked")
}

func (s *Server) setTenantCompat(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		s.notFound(w, r)
		return
	}
	strict, stable := r.PostFormValue("strict_done") == "1", r.PostFormValue("stable_hls_link") == "1"
	tokenless := r.PostFormValue("tokenless_embed") == "1"
	if _, err := s.q.SetTenantCompat(r.Context(), db.SetTenantCompatParams{ID: id, CompatStrictDone: strict, CompatStableHlsLink: stable,
		CompatTokenlessEmbed: tokenless}); err != nil {
		s.notFound(w, r)
		return
	}
	s.auditT(r, &id, s.actor(r), "", "tenant.compat", "tenant", id, map[string]any{"compat_strict_done": strict,
		"compat_stable_hls_link": stable, "compat_tokenless_embed": tokenless}, true)
	redirect(w, r, "/admin/tenants/"+id, "ok.saved")
}

// pageLinkMode is the link mode of admin previews of tenantID's videos: the tenant's origin lock
// decides (ADR 0018). If the setting cannot be read, locked: same-origin admin pages play those too.
func (s *Server) pageLinkMode(ctx context.Context, tenantID string) auth.LinkMode {
	lock, err := s.q.TenantHLSOriginLock(ctx, tenantID)
	if err != nil {
		logx.From(ctx).Error("admin: read the HLS origin lock", "tenant_id", tenantID, "err", err)
		return auth.LinkLocked
	}
	return auth.PageLinkMode(lock)
}

// setTenantHLSLock turns a tenant's HLS origin lock on or off (Phase 18, ADR 0018). Platform
// admins only (permManageTenants); audited with the value before and after.
func (s *Server) setTenantHLSLock(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		s.notFound(w, r)
		return
	}
	on := r.PostFormValue("hls_origin_lock") == "1"
	prev, err := s.q.SetTenantHLSOriginLock(r.Context(), db.SetTenantHLSOriginLockParams{ID: id, HlsOriginLock: on})
	if errors.Is(err, pgx.ErrNoRows) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.auditT(r, &id, s.actor(r), "", "tenant.hls_origin_lock", "tenant", id, map[string]any{"from": prev, "to": on}, true)
	redirect(w, r, "/admin/tenants/"+id, "ok.saved")
}

// ---- videos ---------------------------------------------------------------------------------

type jobAttempt struct {
	ID          int64
	State       string
	Attempt     int
	MaxAttempts int
	CreatedAt   time.Time
	AttemptedAt *time.Time
	FinalizedAt *time.Time
	Errors      []jobError
}

type jobError struct {
	At      time.Time `json:"at"`
	Attempt int       `json:"attempt"`
	Error   string    `json:"error"`
}

type videoView struct {
	Video      db.Video
	TenantName string
	Renditions []db.Rendition
	Metadata   string
	Jobs       []jobAttempt
	HLSPath    string
	PosterPath string
	Viewer     string
	ExpiresIn  int // of the preview link: the player renews it at /admin/videos/{id}/hls-link
	CanRetry   bool
	SourceOK   bool
	Playable   bool     // ready and not deleted: preview and test links
	TestLink   testLink // just generated (no-JavaScript form submit); URL empty otherwise
	Tab        string   // "" (overview), "tracks" or "embed" (test links; editors only)
	Tracks     *tracksView
	LinkTTLs   []testLinkTTL           // choices of the test-link lifetime
	Folders    []db.FolderAncestorsRow // the video's folder and its parents, root first; empty at the root
}

// Folder is the folder the video is in (nil at the root).
func (v videoView) Folder() *db.FolderAncestorsRow {
	if len(v.Folders) == 0 {
		return nil
	}
	return &v.Folders[len(v.Folders)-1]
}

// Qualities lists the ready renditions, lowest first ("360p · 720p"); "" when none is ready.
func (v videoView) Qualities() string {
	var names []string
	for _, r := range v.Renditions {
		if r.Status == "ready" {
			names = append(names, r.Name)
		}
	}
	return strings.Join(names, " · ")
}

func (s *Server) videoPage(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		s.errorPage(w, r, http.StatusNotFound, "err.not_found")
		return
	}
	vid, err := s.Videos.GetAny(r.Context(), id)
	if err != nil || !inScope(s.scope(r), vid.TenantID) {
		s.notFound(w, r)
		return
	}
	opts := videoOpts{}
	if t := r.URL.Query().Get("tab"); t == "tracks" || t == "embed" {
		opts.Tab = t
	}
	s.renderVideo(w, r, vid, opts)
}

// videoOpts selects what the video page shows besides the video itself.
type videoOpts struct {
	Link     *testLink // a just generated test link (no-JavaScript path of createTestLink)
	Tab      string    // "" (overview), "tracks" or "embed"
	TrackErr string    // error of a track action, shown on the tracks tab
	Status   int       // HTTP status (default 200)
}

// renderVideo renders the detail page of vid (already checked against the user's scope),
// optionally with a freshly generated test link (the no-JavaScript path of createTestLink).
func (s *Server) renderVideo(w http.ResponseWriter, r *http.Request, vid db.Video, o videoOpts) {
	ctx := r.Context()
	id := vid.ID
	var err error
	v := videoView{Video: vid, LinkTTLs: testLinkTTLs, Tab: o.Tab}
	if v.Tab == "embed" && !can(s.actor(r), permTestLinks) {
		v.Tab = "" // viewers have no Embed tab
	}
	if o.Link != nil {
		v.TestLink = *o.Link
	}
	if vid.FolderID != nil {
		if v.Folders, err = s.q.FolderAncestors(ctx, *vid.FolderID); err != nil {
			s.internal(w, r, err)
			return
		}
	}
	if v.Tracks, err = s.loadTracks(r, vid); err != nil {
		s.internal(w, r, err)
		return
	}
	v.Tracks.Error = o.TrackErr
	if t, err := s.q.GetTenant(ctx, vid.TenantID); err == nil {
		v.TenantName = t.Name
	}
	if v.Renditions, err = s.Videos.Renditions(ctx, id); err != nil {
		s.internal(w, r, err)
		return
	}
	if len(vid.SourceMetadata) > 0 {
		var buf bytes.Buffer
		if json.Indent(&buf, vid.SourceMetadata, "", "  ") == nil {
			v.Metadata = buf.String()
		}
	}
	rows, err := s.Pool.Query(ctx, `SELECT id, state::text, attempt, max_attempts, created_at, attempted_at, finalized_at,
		COALESCE(errors, '{}')::jsonb[] FROM river_job WHERE kind = 'transcode' AND args->>'video_id' = $1 ORDER BY id DESC LIMIT 20`, id)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	for rows.Next() {
		var j jobAttempt
		var errs [][]byte
		if err := rows.Scan(&j.ID, &j.State, &j.Attempt, &j.MaxAttempts, &j.CreatedAt, &j.AttemptedAt, &j.FinalizedAt, &errs); err != nil {
			rows.Close()
			s.internal(w, r, err)
			return
		}
		for _, e := range errs {
			var je jobError
			if json.Unmarshal(e, &je) == nil && je.Error != "" {
				je.Error = truncate(je.Error, 600)
				j.Errors = append(j.Errors, je)
			}
		}
		v.Jobs = append(v.Jobs, j)
	}
	rows.Close()
	if ok, err := s.Store.Exists(ctx, storage.UploadKey(id)); err == nil {
		v.SourceOK = ok && vid.SourcePurgedAt == nil
	}
	st := video.Status(vid.Status)
	v.CanRetry = vid.DeletedAt == nil && ((st == video.StatusFailed && v.SourceOK) || st == video.StatusUploaded || st == video.StatusProcessing)
	if st == video.StatusReady && vid.DeletedAt == nil {
		// Short-lived, same-origin preview link, renewed by the player; viewer id = the admin.
		link := s.previewLinkFor(ctx, id, vid.TenantID)
		v.HLSPath, v.ExpiresIn = link.Prefix+"/master.m3u8", link.ExpiresIn
		if vid.HasPoster {
			v.PosterPath = link.Prefix + "/poster.jpg"
		}
		if sess, ok := sessionFrom(ctx); ok {
			v.Viewer = "admin:" + sess.Admin.Email
		}
		v.Playable = true
	}
	pd := s.base(r, "videos", "nav.videos")
	pd.Data = v
	status := http.StatusOK
	if o.Status != 0 {
		status = o.Status
	}
	s.render(w, r, status, "video", pd)
}

func (s *Server) retryVideo(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		s.errorPage(w, r, http.StatusNotFound, "err.not_found")
		return
	}
	vid, err := s.Videos.GetAny(r.Context(), id)
	if err != nil || !inScope(s.scope(r), vid.TenantID) {
		s.notFound(w, r)
		return
	}
	exists, _ := s.Store.Exists(r.Context(), storage.UploadKey(id))
	_, err = s.Videos.RetryTranscode(r.Context(), id, exists)
	switch {
	case err == nil:
		s.auditT(r, &vid.TenantID, s.actor(r), "", "video.retry", "video", id, nil, true)
		redirect(w, r, "/admin/videos/"+id, "ok.retried")
	case errors.Is(err, video.ErrSourceMissing):
		s.auditT(r, &vid.TenantID, s.actor(r), "", "video.retry", "video", id, map[string]any{"error": "source missing"}, false)
		redirect(w, r, "/admin/videos/"+id, "err.source_missing")
	case errors.Is(err, video.ErrInvalidTransition), errors.Is(err, video.ErrDeleted):
		redirect(w, r, "/admin/videos/"+id, "err.state")
	case errors.Is(err, video.ErrNotFound):
		s.errorPage(w, r, http.StatusNotFound, "err.not_found")
	default:
		s.internal(w, r, err)
	}
}

func (s *Server) deleteVideo(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	v, err := s.Videos.GetAny(r.Context(), id)
	if !validID(id) || err != nil || !inScope(s.scope(r), v.TenantID) {
		s.notFound(w, r)
		return
	}
	if err := s.Videos.Delete(r.Context(), v.TenantID, id); err != nil && !errors.Is(err, video.ErrNotFound) {
		s.internal(w, r, err)
		return
	}
	s.auditT(r, &v.TenantID, s.actor(r), "", "video.delete", "video", id, map[string]any{"tenant_id": v.TenantID, "title": v.Title}, true)
	redirect(w, r, "/admin/videos/"+id, "ok.deleted")
}

// ---- upload ---------------------------------------------------------------------------------

type uploadView struct {
	Tenants    []db.AdminTenantStatsRow
	TenantID   string
	TenantName string
	Folders    []db.FolderPathsRow
	FolderID   string                  // destination ("" = the tenant's root)
	Crumbs     []db.FolderAncestorsRow // path of the destination folder
	LangNames  string                  // JSON: ISO 639-1 → endonym
}

// sidecarLanguages is the language table for matching "lesson1.uz.srt" in the browser.
func sidecarLanguages() (alias, names string) {
	a, n := map[string]string{}, map[string]string{}
	for _, l := range lang.All() {
		a[l.Code], a[l.Alpha3], n[l.Code] = l.Code, l.Code, l.Name
		if l.Alpha3B != "" {
			a[l.Alpha3B] = l.Code
		}
	}
	ab, _ := json.Marshal(a)
	nb, _ := json.Marshal(n)
	return string(ab), string(nb)
}

// uploadPage: destination tenant (platform admins choose; tenant users have exactly one) and
// folder; the queue itself lives in the browser (upload.js).
func (s *Server) uploadPage(w http.ResponseWriter, r *http.Request) {
	scope := s.scope(r)
	ts, err := s.q.AdminTenantStats(r.Context(), scope)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	v := uploadView{Tenants: ts}
	_, v.LangNames = sidecarLanguages()
	// "Upload here" from a folder view: the folder is the destination and decides the tenant. A
	// folder outside the user's tenant (or a malformed id) is not found — never a silent fallback.
	if fid := r.URL.Query().Get("folder"); fid != "" {
		f, ok := s.folderInScope(r, fid)
		if !ok {
			s.notFound(w, r)
			return
		}
		v.FolderID, v.TenantID = f.ID, f.TenantID
		if v.Crumbs, err = s.q.FolderAncestors(r.Context(), f.ID); err != nil {
			s.internal(w, r, err)
			return
		}
	}
	if v.TenantID == "" {
		v.TenantID = r.URL.Query().Get("tenant")
	}
	if scope != nil {
		v.TenantID = *scope
	}
	known := false
	for _, t := range ts {
		known = known || t.ID == v.TenantID
	}
	if !known && len(ts) > 0 {
		v.TenantID = ts[0].ID
	}
	for _, t := range ts {
		if t.ID == v.TenantID {
			v.TenantName = t.Name
		}
	}
	if v.TenantID != "" {
		if v.Folders, err = s.q.FolderPaths(r.Context(), v.TenantID); err != nil {
			s.internal(w, r, err)
			return
		}
	}
	pd := s.base(r, "upload", "nav.upload")
	pd.Data = v
	s.render(w, r, http.StatusOK, "upload", pd)
}

// uploadCreate creates a video for a tenant and returns a per-video upload token; the browser
// then uploads with tus directly to /v1/uploads/ (resumable).
func (s *Server) uploadCreate(w http.ResponseWriter, r *http.Request) {
	tid, ok := tenantFor(s.scope(r), r.PostFormValue("tenant_id"))
	var folderID *string
	if fid := r.PostFormValue("folder_id"); fid != "" {
		f, found := s.folderInScope(r, fid)
		if !found {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "folder not found"})
			return
		}
		folderID, tid, ok = &f.ID, f.TenantID, true // the folder decides the tenant
	}
	// Title = the file name without its extension (unless a title is given explicitly).
	title := strings.TrimSpace(r.PostFormValue("title"))
	if title == "" {
		title = titleFromFilename(r.PostFormValue("filename"))
	}
	size, err := strconv.ParseInt(r.PostFormValue("size"), 10, 64)
	if !ok || err != nil || size <= 0 || len(title) > 500 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid"})
		return
	}
	mode := video.DuplicateReject
	switch r.PostFormValue("on_duplicate") {
	case "replace":
		if !can(s.actor(r), permEditContent) { // replacing deletes the existing video
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
			return
		}
		mode = video.DuplicateReplace
	case "keep":
		mode = video.DuplicateKeep
	}
	// adopt=1: the browser was reloaded while an earlier create for this item was in flight and
	// never learned its id. Hand back that video (same admin, folder, title and size, upload never
	// started) instead of reporting it as a duplicate of itself and leaving an orphan behind.
	if r.PostFormValue("adopt") == "1" {
		if a := s.actor(r); a != nil {
			id, err := s.q.FindAdoptableUpload(r.Context(), db.FindAdoptableUploadParams{TenantID: tid, FolderID: folderID,
				Title: title, Size: size, AdminID: &a.ID})
			if err == nil {
				s.uploadCreated(w, r, tid, id, title, size, folderID, nil, true)
				return
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				s.internal(w, r, err)
				return
			}
		}
	}
	v, replaced, err := s.Videos.CreateIn(r.Context(), video.CreateParams{TenantID: tid, FolderID: folderID, Title: title, SizeBytes: &size, OnDuplicate: mode})
	if errors.Is(err, video.ErrDuplicate) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "duplicate", "duplicate": true, "title": title})
		return
	}
	if errors.Is(err, video.ErrTooLarge) || errors.Is(err, video.ErrQuotaExceeded) || errors.Is(err, video.ErrInvalidArgument) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()}) // the tenant's limits, said as they are
		return
	}
	if err != nil {
		s.internalJSON(w, r, err) // logged here; the answer carries no SQL, table or constraint names
		return
	}
	s.uploadCreated(w, r, tid, v.ID, v.Title, size, folderID, replaced, false)
}

// uploadCreated answers a successful uploadCreate: a fresh upload token for the video, audited.
func (s *Server) uploadCreated(w http.ResponseWriter, r *http.Request, tid, id, title string, size int64, folderID *string,
	replaced []string, adopted bool) {
	tok, claims, err := s.signUpload(r, auth.Claims{VideoID: id, TenantID: tid})
	if err != nil {
		s.internal(w, r, err)
		return
	}
	details := map[string]any{"tenant_id": tid, "title": title, "size": size, "folder_id": folderID, "replaced": replaced}
	if adopted {
		details["adopted"] = true
	}
	s.auditT(r, &tid, s.actor(r), "", "video.upload.create", "video", id, details, true)
	writeJSON(w, http.StatusCreated, map[string]any{
		"video_id": id, "title": title, "upload_url": "/v1/uploads/", "upload_token": tok, "expires_at": claims.ExpiresAt().UTC(),
		"video_url": "/admin/videos/" + id, "adopted": adopted,
	})
}

// uploadCancel deletes a video created by the upload page whose upload has not finished. It
// needs only the upload permission: a finished video is never deleted here (409), that stays
// with the edit permission (deleteVideo).
func (s *Server) uploadCancel(w http.ResponseWriter, r *http.Request) {
	id := r.PostFormValue("video_id")
	if !validID(id) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid"})
		return
	}
	v, err := s.Videos.GetAny(r.Context(), id)
	if err != nil || !inScope(s.scope(r), v.TenantID) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	switch err := s.Videos.CancelUpload(r.Context(), v.TenantID, id); {
	case errors.Is(err, video.ErrUploadFinished):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "upload already finished"})
		return
	case errors.Is(err, video.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	case err != nil:
		s.internal(w, r, err)
		return
	}
	s.auditT(r, &v.TenantID, s.actor(r), "", "video.upload.cancel", "video", id, map[string]any{"tenant_id": v.TenantID, "title": v.Title}, true)
	writeJSON(w, http.StatusOK, map[string]string{"status": "cancelled"})
}

// ---- webhooks -------------------------------------------------------------------------------

type webhooksView struct {
	Endpoints []db.AdminListWebhookEndpointsRow
	Tenants   []db.AdminTenantStatsRow
	TenantID  string
}

// Tenant is the chosen tenant (always set for tenant users); nil when a platform admin sees all.
func (v webhooksView) Tenant() *db.AdminTenantStatsRow { return chosenTenant(v.Tenants, v.TenantID) }

func (s *Server) webhooksPage(w http.ResponseWriter, r *http.Request) {
	scope := s.scope(r)
	v := webhooksView{TenantID: r.URL.Query().Get("tenant")}
	if scope != nil {
		v.TenantID = *scope
	}
	var tid *string
	if validID(v.TenantID) {
		tid = &v.TenantID
	}
	var err error
	if v.Endpoints, err = s.q.AdminListWebhookEndpoints(r.Context(), tid); err != nil {
		s.internal(w, r, err)
		return
	}
	if v.Tenants, err = s.q.AdminTenantStats(r.Context(), scope); err != nil {
		s.internal(w, r, err)
		return
	}
	pd := s.base(r, "webhooks", "nav.webhooks")
	pd.Data = v
	s.render(w, r, http.StatusOK, "webhooks", pd)
}

type webhookView struct {
	Endpoint   db.WebhookEndpoint
	TenantName string
	Deliveries []db.WebhookDelivery
}

func (s *Server) webhookPage(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ep, err := s.q.GetWebhookEndpoint(r.Context(), id)
	if !validID(id) || err != nil || !inScope(s.scope(r), ep.TenantID) {
		s.notFound(w, r)
		return
	}
	v := webhookView{Endpoint: ep}
	if t, err := s.q.GetTenant(r.Context(), ep.TenantID); err == nil {
		v.TenantName = t.Name
	}
	if v.Deliveries, err = s.q.AdminListDeliveries(r.Context(), db.AdminListDeliveriesParams{EndpointID: id, Lim: 100}); err != nil {
		s.internal(w, r, err)
		return
	}
	pd := s.base(r, "webhooks", "nav.webhooks")
	pd.Data = v
	s.render(w, r, http.StatusOK, "webhook", pd)
}

func (s *Server) resendDelivery(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		s.errorPage(w, r, http.StatusNotFound, "err.not_found")
		return
	}
	var nd db.WebhookDelivery
	err := db.InTx(r.Context(), s.Pool, func(tx pgx.Tx) error {
		var err error
		// The copy only matches a delivery inside the user's tenant (ErrNoRows → 404 otherwise).
		if nd, err = s.q.WithTx(tx).CopyWebhookDelivery(r.Context(), db.CopyWebhookDeliveryParams{SourceID: id, TenantID: s.scope(r)}); err != nil {
			return err
		}
		return s.Queue.EnqueueWebhook(r.Context(), tx, nd.ID, s.WebhookMaxAttempts)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		s.errorPage(w, r, http.StatusNotFound, "err.not_found")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.auditT(r, &nd.TenantID, s.actor(r), "", "webhook.resend", "webhook_delivery", id, map[string]any{"new_delivery_id": nd.ID, "event_id": nd.EventID}, true)
	redirect(w, r, "/admin/webhooks/"+nd.EndpointID, "ok.resent")
}

// ---- audit ----------------------------------------------------------------------------------

type auditView struct {
	Entries     []db.AdminAuditLog
	Actions     []string
	Admins      []db.Admin
	Email       string
	Action      string
	From, To    string
	NextURL     string // the next (older) page; a whole URL so html/template keeps its query
	FailureOnly bool
	TenantName  string       // the tenant of a tenant admin (page header); "" for a platform admin
	Ranges      []auditRange // quick periods above the table
}

// auditRange is one quick period link ("Bugun", "7 kun", …) above the audit table.
type auditRange struct {
	Label string // message key
	URL   string // the audit page for the period, other filters kept
	On    bool   // the filters show exactly this period
}

// auditRanges are the quick periods for the filters in v: all time, today and the last 7 and 30
// days, counted in the panel's time zone up to and including the day of now.
func auditRanges(v auditView, now time.Time) []auditRange {
	day := now.In(displayLoc)
	today := day.Format("2006-01-02")
	periods := []struct {
		key  string
		days int
	}{{"audit.all_time", 0}, {"audit.today", 1}, {"audit.days7", 7}, {"audit.days30", 30}}
	out := make([]auditRange, 0, len(periods))
	for _, p := range periods {
		q := url.Values{}
		if v.Email != "" {
			q.Set("admin", v.Email)
		}
		if v.Action != "" {
			q.Set("action", v.Action)
		}
		from, to := "", ""
		if p.days > 0 {
			from, to = day.AddDate(0, 0, 1-p.days).Format("2006-01-02"), today
			q.Set("from", from)
			q.Set("to", to)
		}
		u := "/admin/audit"
		if len(q) > 0 {
			u += "?" + q.Encode()
		}
		out = append(out, auditRange{Label: p.key, URL: u, On: v.From == from && v.To == to})
	}
	return out
}

func (s *Server) auditPage(w http.ResponseWriter, r *http.Request) {
	qv := r.URL.Query()
	v := auditView{Email: qv.Get("admin"), Action: qv.Get("action"), From: qv.Get("from"), To: qv.Get("to")}
	scope := s.scope(r)
	p := db.ListAuditParams{Lim: 101, TenantID: scope}
	if v.Email != "" {
		p.AdminEmail = &v.Email
	}
	if v.Action != "" {
		p.Action = &v.Action
	}
	p.Since = parseDate(v.From)
	if t := parseDate(v.To); t != nil {
		end := t.Add(24 * time.Hour)
		p.Until = &end
	}
	if b, err := strconv.ParseInt(qv.Get("before"), 10, 64); err == nil {
		p.BeforeID = &b
	}
	var err error
	if v.Entries, err = s.q.ListAudit(r.Context(), p); err != nil {
		s.internal(w, r, err)
		return
	}
	if len(v.Entries) > 100 {
		v.Entries = v.Entries[:100]
		nv := url.Values{}
		for k, val := range map[string]string{"admin": v.Email, "action": v.Action, "from": v.From, "to": v.To} {
			if val != "" {
				nv.Set(k, val)
			}
		}
		nv.Set("before", strconv.FormatInt(v.Entries[len(v.Entries)-1].ID, 10))
		v.NextURL = "/admin/audit?" + nv.Encode()
	}
	if v.Actions, err = s.q.ListAuditActions(r.Context(), scope); err != nil {
		s.internal(w, r, err)
		return
	}
	if v.Admins, err = s.q.ListAdmins(r.Context(), scope); err != nil {
		s.internal(w, r, err)
		return
	}
	if scope != nil {
		if t, err := s.q.GetTenant(r.Context(), *scope); err == nil {
			v.TenantName = t.Name
		}
	}
	v.Ranges = auditRanges(v, time.Now())
	pd := s.base(r, "audit", "nav.audit")
	pd.Data = v
	s.render(w, r, http.StatusOK, "audit", pd)
}

// titleFromFilename: "Lesson 1.final.mp4" → "Lesson 1.final" (directory parts are dropped).
func titleFromFilename(name string) string {
	if i := strings.LastIndexAny(name, "/\\"); i >= 0 {
		name = name[i+1:]
	}
	if i := strings.LastIndex(name, "."); i > 0 {
		name = name[:i]
	}
	return strings.TrimSpace(name)
}
