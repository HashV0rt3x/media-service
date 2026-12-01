package db_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"media-service/internal/db"
	"media-service/internal/dbtest"
)

func mustTenant(t *testing.T, q *db.Queries, name string, domains ...string) db.Tenant {
	t.Helper()
	tn, err := q.CreateTenant(context.Background(), db.CreateTenantParams{Name: name, AllowedDomains: append([]string{}, domains...),
		MaxUploadBytes: 1 << 30, MaxDurationSeconds: 3600, StorageQuotaBytes: 1 << 40})
	if err != nil {
		t.Fatal(err)
	}
	return tn
}

func mustVideo(t *testing.T, pool *pgxpool.Pool, tenantID string, id ...string) string {
	t.Helper()
	var out string
	var err error
	if len(id) > 0 {
		err = pool.QueryRow(context.Background(), `INSERT INTO videos (id, tenant_id, title) VALUES ($1, $2, 'v') RETURNING id`, id[0], tenantID).Scan(&out)
	} else {
		err = pool.QueryRow(context.Background(), `INSERT INTO videos (tenant_id, title) VALUES ($1, 'v') RETURNING id`, tenantID).Scan(&out)
	}
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sqlState(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

// An alias can never equal another video's id or alias, in any tenant (unique violation 23505),
// and a new video can never take an id that is already an alias.
func TestVideoPublicIDsAreGloballyUnique(t *testing.T) {
	pool := dbtest.New(t)
	q := db.New(pool)
	ctx := context.Background()
	a, b := mustTenant(t, q, "A"), mustTenant(t, q, "B")
	va, vb := mustVideo(t, pool, a.ID), mustVideo(t, pool, b.ID)

	own, err := q.ResolveVideoPublicID(ctx, va)
	if err != nil || own.Kind != "id" || own.VideoID != va || own.TenantID != a.ID {
		t.Fatalf("own id not registered by the trigger: %+v %v", own, err)
	}
	if _, err := q.AddVideoAlias(ctx, db.AddVideoAliasParams{PublicID: "199511994", TenantID: a.ID, VideoID: va, Source: "kinescope"}); err != nil {
		t.Fatal(err)
	}
	kinescopeUUID := "7c1e0a52-0d6b-4f3c-9a3e-5b2f1d8e9a10"
	if _, err := q.AddVideoAlias(ctx, db.AddVideoAliasParams{PublicID: kinescopeUUID, TenantID: a.ID, VideoID: va, Source: "kinescope"}); err != nil {
		t.Fatal(err)
	}

	collisions := []struct {
		name string
		p    db.AddVideoAliasParams
	}{
		{"same alias, other tenant", db.AddVideoAliasParams{PublicID: "199511994", TenantID: b.ID, VideoID: vb}},
		{"same alias, same tenant, other video", db.AddVideoAliasParams{PublicID: "199511994", TenantID: a.ID, VideoID: mustVideo(t, pool, a.ID)}},
		{"alias equal to another tenant's video id", db.AddVideoAliasParams{PublicID: va, TenantID: b.ID, VideoID: vb}},
		{"alias equal to an own-tenant video id", db.AddVideoAliasParams{PublicID: vb, TenantID: b.ID, VideoID: mustVideo(t, pool, b.ID)}},
	}
	for _, c := range collisions {
		if _, err := q.AddVideoAlias(ctx, c.p); sqlState(err) != "23505" {
			t.Errorf("%s: err = %v, want unique violation", c.name, err)
		}
	}
	// a video cannot be created with an id that is already an alias (any tenant)
	if _, err := pool.Exec(ctx, `INSERT INTO videos (id, tenant_id, title) VALUES ($1, $2, 'x')`, kinescopeUUID, b.ID); sqlState(err) != "23505" {
		t.Errorf("video with an aliased id: err = %v, want unique violation", err)
	}
	// format check and tenant/video consistency (alias must point at a video of its own tenant)
	if _, err := q.AddVideoAlias(ctx, db.AddVideoAliasParams{PublicID: "not an id!", TenantID: a.ID, VideoID: va}); sqlState(err) != "23514" {
		t.Errorf("malformed alias: err = %v, want check violation", err)
	}
	if _, err := q.AddVideoAlias(ctx, db.AddVideoAliasParams{PublicID: "12345", TenantID: b.ID, VideoID: va}); sqlState(err) != "23503" {
		t.Errorf("alias in tenant B for A's video: err = %v, want foreign key violation", err)
	}
	// soft delete keeps the ids reserved
	if _, err := pool.Exec(ctx, `UPDATE videos SET deleted_at = now() WHERE id = $1`, va); err != nil {
		t.Fatal(err)
	}
	if _, err := q.AddVideoAlias(ctx, db.AddVideoAliasParams{PublicID: "199511994", TenantID: b.ID, VideoID: vb}); sqlState(err) != "23505" {
		t.Errorf("alias of a soft-deleted video was reusable: %v", err)
	}
	aliases, err := q.ListVideoAliases(ctx, va)
	if err != nil || len(aliases) != 2 {
		t.Fatalf("aliases of A's video: %v %v", aliases, err)
	}
}

func TestPrivacyDomainsFollowAllowedDomains(t *testing.T) {
	pool := dbtest.New(t)
	q := db.New(pool)
	ctx := context.Background()
	tn := mustTenant(t, q, "T", "a.uz", "*.b.uz")
	type row struct {
		id, domain string
		archived   bool
	}
	rows := func() map[string]row {
		rs, err := pool.Query(ctx, `SELECT id, domain, archived_at IS NOT NULL FROM privacy_domains WHERE tenant_id = $1`, tn.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer rs.Close()
		out := map[string]row{}
		for rs.Next() {
			var r row
			if err := rs.Scan(&r.id, &r.domain, &r.archived); err != nil {
				t.Fatal(err)
			}
			out[r.domain] = r
		}
		return out
	}
	first := rows()
	if len(first) != 2 || first["a.uz"].archived || first["*.b.uz"].archived {
		t.Fatalf("after create: %+v", first)
	}
	if _, err := q.UpdateTenantDomains(ctx, db.UpdateTenantDomainsParams{ID: tn.ID, AllowedDomains: []string{"*.b.uz", "c.uz"}}); err != nil {
		t.Fatal(err)
	}
	second := rows()
	if !second["a.uz"].archived || second["*.b.uz"].archived || second["c.uz"].archived || len(second) != 3 {
		t.Fatalf("after update: %+v", second)
	}
	if second["*.b.uz"].id != first["*.b.uz"].id {
		t.Fatal("a kept domain changed its id")
	}
	if _, err := q.UpdateTenantDomains(ctx, db.UpdateTenantDomainsParams{ID: tn.ID, AllowedDomains: []string{"A.uz"}}); err != nil {
		t.Fatal(err)
	}
	third := rows()
	if third["a.uz"].archived || third["a.uz"].id != first["a.uz"].id || !third["c.uz"].archived {
		t.Fatalf("re-adding (case-insensitive) must un-archive the same row: %+v", third)
	}
}

func TestPostersAndProjects(t *testing.T) {
	pool := dbtest.New(t)
	q := db.New(pool)
	ctx := context.Background()
	tn := mustTenant(t, q, "T")
	v := mustVideo(t, pool, tn.ID)

	// the worker's poster becomes the first, active poster; recording it twice is a no-op
	for range 2 {
		if _, err := pool.Exec(ctx, `UPDATE videos SET has_poster = true WHERE id = $1`, v); err != nil {
			t.Fatal(err)
		}
		if err := q.InsertAutoPoster(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM posters WHERE video_id = $1 AND source = 'auto' AND active`, v).Scan(&n); err != nil || n != 1 {
		t.Fatalf("auto posters: %d %v", n, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO posters (tenant_id, video_id, source, status, active) VALUES ($1, $2, 'frame', 'done', true)`, tn.ID, v); sqlState(err) != "23505" {
		t.Errorf("second active poster: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO posters (tenant_id, video_id, source, status, active) VALUES ($1, $2, 'frame', 'processing', true)`, tn.ID, v); sqlState(err) != "23514" {
		t.Errorf("active poster that is not done: %v", err)
	}
	other := mustTenant(t, q, "O")
	if _, err := pool.Exec(ctx, `INSERT INTO posters (tenant_id, video_id, source) VALUES ($1, $2, 'frame')`, other.ID, v); sqlState(err) != "23503" {
		t.Errorf("poster in another tenant: %v", err)
	}

	// D1: projects are root folders; only projects carry privacy settings
	var proj string
	if err := pool.QueryRow(ctx, `INSERT INTO folders (tenant_id, name, kind, privacy_type, privacy_domains)
		VALUES ($1, 'Course', 'project', 'custom', '{lms.example.uz}') RETURNING id`, tn.ID).Scan(&proj); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO folders (tenant_id, parent_id, name, kind) VALUES ($1, $2, 'Nested', 'project')`, tn.ID, proj); sqlState(err) != "23514" {
		t.Errorf("nested project: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO folders (tenant_id, parent_id, name, privacy_type) VALUES ($1, $2, 'F', 'nowhere')`, tn.ID, proj); sqlState(err) != "23514" {
		t.Errorf("privacy on a plain folder: %v", err)
	}
}

func TestCompatTokensStoreOnlyHashes(t *testing.T) {
	pool := dbtest.New(t)
	q := db.New(pool)
	ctx := context.Background()
	tn := mustTenant(t, q, "T")
	hash := make([]byte, 32)
	if _, err := q.CreateCompatToken(ctx, db.CreateCompatTokenParams{TenantID: tn.ID, TokenHash: hash, Scopes: []string{"read"}}); err != nil {
		t.Fatal(err)
	}
	bad := []db.CreateCompatTokenParams{
		{TenantID: tn.ID, TokenHash: []byte("e51e55a1-7615-493e-9055-10ac9cc44ccd"), Scopes: []string{"read"}}, // plaintext-sized value
		{TenantID: tn.ID, TokenHash: append(make([]byte, 31), 1), Scopes: []string{"admin"}},
		{TenantID: tn.ID, TokenHash: append(make([]byte, 31), 2), Scopes: []string{}},
	}
	for i, p := range bad {
		if _, err := q.CreateCompatToken(ctx, p); sqlState(err) != "23514" {
			t.Errorf("[%d] err = %v, want check violation", i, err)
		}
	}
	if _, err := q.CreateCompatToken(ctx, db.CreateCompatTokenParams{TenantID: tn.ID, TokenHash: hash, Scopes: []string{"read"}}); sqlState(err) != "23505" {
		t.Errorf("duplicate hash: %v", err)
	}
	rows, err := q.ListCompatTokens(ctx, &tn.ID)
	if err != nil || len(rows) != 1 || !slices.Equal(rows[0].Scopes, []string{"read"}) {
		t.Fatalf("list: %+v %v", rows, err)
	}
}

// Webhook Basic auth is only for Kinescope-format endpoints.
func TestWebhookBasicAuthCompatOnly(t *testing.T) {
	pool := dbtest.New(t)
	q := db.New(pool)
	ctx := context.Background()
	tn := mustTenant(t, q, "T")
	if _, err := pool.Exec(ctx, `INSERT INTO webhook_endpoints (tenant_id, url, secret_enc, events, basic_login, basic_password_enc)
		VALUES ($1, 'https://x.uz/h', '\x00', '{video.ready}', 'u', '\x01')`, tn.ID); sqlState(err) != "23514" {
		t.Errorf("basic auth on a native endpoint: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO webhook_endpoints (tenant_id, url, secret_enc, events, format, name, basic_login, basic_password_enc)
		VALUES ($1, 'https://x.uz/h', '\x00', '{media.update.status}', 'compat', 'lms', 'u', '\x01')`, tn.ID); err != nil {
		t.Errorf("compat endpoint with basic auth: %v", err)
	}
}
