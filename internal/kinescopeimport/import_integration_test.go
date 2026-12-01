package kinescopeimport_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"media-service/internal/db"
	"media-service/internal/dbtest"
	"media-service/internal/fetch"
	"media-service/internal/kinescopeimport"
	"media-service/internal/queue"
	"media-service/internal/storage"
	"media-service/internal/tracks"
	"media-service/internal/video"
)

const (
	token = "e51e55a1-7615-493e-9055-10ac9cc44ccd"
	p1    = "a1b2c3d4-0000-4000-8000-000000000001"
	p2    = "a1b2c3d4-0000-4000-8000-000000000002"
	f1    = "b1b2c3d4-0000-4000-8000-000000000001"
	f2    = "b1b2c3d4-0000-4000-8000-000000000002"
	v1    = "c1b2c3d4-0000-4000-8000-000000000001" // original + subtitle + poster + numeric alias
	v2    = "c1b2c3d4-0000-4000-8000-000000000002" // renditions only
	v3    = "c1b2c3d4-0000-4000-8000-000000000003" // not downloadable
	v4    = "c1b2c3d4-0000-4000-8000-000000000004" // base58 alias
	sub1  = "d1b2c3d4-0000-4000-8000-000000000001"
	post1 = "e1b2c3d4-0000-4000-8000-000000000001"
)

// mock is a Kinescope API built from docs/kinescope-compat/contract.md (envelopes, pagination,
// error format), with knobs for the failure cases.
type mock struct {
	mu           sync.Mutex
	srv          *httptest.Server
	video        []byte
	poster       []byte
	failV1       bool // download of v1's file answers 500
	got429       bool
	got500       bool
	requests     int
	writeMethods int
}

func newMock(t *testing.T) *mock {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "sample_small_noaudio.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 32, 18))
	var pb bytes.Buffer
	_ = png.Encode(&pb, img)
	m := &mock{video: b, poster: pb.Bytes()}
	m.srv = httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mock) write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (m *mock) list(w http.ResponseWriter, r *http.Request, items []map[string]any, maxPerPage int) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	if page < 1 {
		page = 1
	}
	per = min(max(per, 1), maxPerPage)
	start, end := min((page-1)*per, len(items)), min(page*per, len(items))
	m.write(w, 200, map[string]any{"meta": map[string]any{"pagination": map[string]any{"page": page, "per_page": per, "total": len(items)},
		"order": map[string]string{"created_at": "desc"}}, "data": items[start:end]})
}

func (m *mock) videoObj(id string) map[string]any {
	f := m.srv.URL + "/files/"
	v := map[string]any{"id": id, "project_id": p1, "folder_id": nil, "title": "Video " + id[len(id)-1:], "subtitle": "", "description": "desc " + id[len(id)-1:],
		"status": "done", "duration": 2.0, "tags": []string{"kurs"}, "privacy_type": "anywhere", "privacy_domains": []string{},
		"play_link": "https://kinescope.io/" + id, "embed_link": "https://kinescope.io/embed/" + id, "assets": []any{}, "poster": nil, "subtitles": []any{}}
	switch id {
	case v1:
		v["folder_id"], v["short_id"], v["play_link"] = f2, 199511994, "https://kinescope.io/199511994"
		v["assets"] = []any{map[string]any{"quality": "original", "resolution": "640x360", "download_link": f + "v1.mp4"},
			map[string]any{"quality": "360p", "resolution": "640x360", "download_link": ""}}
		v["subtitles"] = []any{map[string]any{"id": sub1, "language": "ru", "description": "Русский", "url": f + "ru.vtt"}}
		v["poster"] = map[string]any{"id": post1, "active": true, "status": "done", "original": f + "poster.png"}
	case v2:
		v["assets"] = []any{map[string]any{"quality": "360p", "resolution": "640x360", "download_link": f + "v2-360.mp4"},
			map[string]any{"quality": "720p", "resolution": "1280x720", "download_link": f + "v2-720.mp4"}}
	case v3:
		v["project_id"], v["assets"] = p2, []any{map[string]any{"quality": "720p", "resolution": "1280x720", "download_link": ""}}
	case v4:
		v["project_id"], v["embed_link"] = p2, "https://kinescope.io/embed/3kAyiWTAZQKKZxg1GfjKvS"
		v["assets"] = []any{map[string]any{"quality": "original", "download_link": f + "v4.mp4"}}
	}
	return v
}

func (m *mock) serve(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests++
	if r.Method != http.MethodGet {
		m.writeMethods++
	}
	if strings.HasPrefix(r.URL.Path, "/files/") {
		switch name := strings.TrimPrefix(r.URL.Path, "/files/"); {
		case name == "v1.mp4" && m.failV1:
			http.Error(w, "storage down", http.StatusInternalServerError)
		case strings.HasSuffix(name, ".mp4"):
			_, _ = w.Write(m.video)
		case name == "ru.vtt":
			_, _ = io.WriteString(w, "WEBVTT\n\n00:00:00.500 --> 00:00:01.500\nПривет\n")
		case name == "poster.png":
			_, _ = w.Write(m.poster)
		default:
			http.NotFound(w, r)
		}
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+token {
		m.write(w, 401, map[string]any{"error": map[string]any{"code": 100102, "message": "unauthorized"}})
		return
	}
	switch p := r.URL.Path; {
	case p == "/v1/projects":
		if !m.got429 { // the first call is rate limited
			m.got429 = true
			w.Header().Set("Retry-After", "1")
			m.write(w, 429, map[string]any{"error": map[string]any{"code": 429429, "message": "too many requests"}})
			return
		}
		m.list(w, r, []map[string]any{
			{"id": p1, "name": "Robototexnika", "privacy_type": "custom", "privacy_domains": []string{"lms.example.uz"}},
			{"id": p2, "name": "Matematika", "privacy_type": "anywhere", "privacy_domains": []string{}},
		}, 100)
	case p == "/v1/projects/"+p1+"/folders":
		m.list(w, r, []map[string]any{ // child listed first on purpose
			{"id": f2, "name": "1-dars", "project_id": p1, "parent_id": f1},
			{"id": f1, "name": "1-modul", "project_id": p1, "parent_id": nil},
		}, 100)
	case p == "/v1/projects/"+p2+"/folders":
		m.list(w, r, nil, 100)
	case p == "/v1/videos":
		ids := map[string][]string{p1: {v1, v2}, p2: {v3, v4}}[r.URL.Query().Get("project_id")]
		var items []map[string]any
		for _, id := range ids {
			items = append(items, map[string]any{"id": id})
		}
		m.list(w, r, items, 1) // one per page: pagination is exercised
	case strings.HasPrefix(p, "/v1/videos/") && strings.HasSuffix(p, "/subtitles"):
		m.write(w, 200, map[string]any{"data": nil})
	case strings.HasPrefix(p, "/v1/videos/"):
		id := strings.TrimPrefix(p, "/v1/videos/")
		if id == v2 && !m.got500 {
			m.got500 = true
			m.write(w, 500, map[string]any{"error": map[string]any{"code": 500500, "message": "no message available"}})
			return
		}
		m.write(w, 200, map[string]any{"data": m.videoObj(id)})
	default:
		m.write(w, 404, map[string]any{"error": map[string]any{"code": 400404, "message": "not found"}})
	}
}

type env struct {
	pool   *pgxpool.Pool
	q      *db.Queries
	store  storage.Storage
	videos *video.Service
	im     *kinescopeimport.Importer
	m      *mock
	tenant db.Tenant
	sleeps []time.Duration
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool := dbtest.New(t)
	store, err := storage.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := queue.NewInsertOnly(pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{pool: pool, q: db.New(pool), store: store, videos: video.NewService(pool, jobs, nil, 1<<30), m: newMock(t)}
	c := kinescopeimport.NewClient(e.m.srv.URL, token, 1000)
	c.Sleep = func(d time.Duration) { e.sleeps = append(e.sleeps, d) }
	e.im = &kinescopeimport.Importer{Pool: pool, Videos: e.videos, Tracks: tracks.New(pool, store, nil, jobs), Store: store,
		Fetch: fetch.New(true), Client: c}
	if e.tenant, err = e.q.CreateTenant(context.Background(), db.CreateTenantParams{Name: "MyRobo", AllowedDomains: []string{},
		MaxUploadBytes: 1 << 30, MaxDurationSeconds: 3600, StorageQuotaBytes: 1 << 40}); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func statuses(rep kinescopeimport.Report) map[string]string {
	out := map[string]string{}
	for _, it := range rep.Items {
		out[it.Kind+":"+it.SourceID] = it.Status
	}
	return out
}

func TestDryRunWritesNothing(t *testing.T) {
	e := newEnv(t)
	rep, err := e.im.Run(context.Background(), kinescopeimport.Options{TenantID: e.tenant.ID})
	if err != nil {
		t.Fatal(err)
	}
	st := statuses(rep)
	want := map[string]string{"project:" + p1: "would_import", "project:" + p2: "would_import", "folder:" + f1: "would_import",
		"folder:" + f2: "would_import", "video:" + v1: "would_import", "video:" + v2: "would_import", "video:" + v3: "not_downloadable",
		"video:" + v4: "would_import", "subtitle:" + sub1: "would_import", "poster:" + post1: "would_import"}
	for k, v := range want {
		if st[k] != v {
			t.Errorf("%s: %s, want %s", k, st[k], v)
		}
	}
	if !rep.DryRun || len(rep.NotDownloadable) != 1 || rep.NotDownloadable[0].SourceID != v3 {
		t.Errorf("report: %+v", rep)
	}
	for _, tbl := range []string{"folders", "videos", "import_items", "import_runs", "video_public_ids"} {
		if n := e.count(t, "SELECT count(*) FROM "+tbl); n != 0 {
			t.Errorf("dry run wrote %d rows into %s", n, tbl)
		}
	}
	if e.m.writeMethods != 0 {
		t.Errorf("the importer sent %d non-GET requests to the source", e.m.writeMethods)
	}
	// 429 (≥ 5 s or Retry-After) and the 500 were retried
	slept5 := false
	for _, d := range e.sleeps {
		slept5 = slept5 || d >= 5*time.Second
	}
	if !e.m.got429 || !e.m.got500 || !slept5 {
		t.Errorf("retries: 429=%v 500=%v sleeps=%v", e.m.got429, e.m.got500, e.sleeps)
	}
}

func TestApplyResumeAndIdempotence(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.m.failV1 = true
	rep, err := e.im.Run(ctx, kinescopeimport.Options{TenantID: e.tenant.ID, Apply: true})
	if err != nil {
		t.Fatal(err)
	}
	st := statuses(rep)
	if st["video:"+v1] != "failed" || st["video:"+v2] != "imported" || st["video:"+v4] != "imported" || st["video:"+v3] != "not_downloadable" ||
		st["project:"+p1] != "imported" || st["folder:"+f2] != "imported" {
		t.Fatalf("first run: %v", st)
	}
	// ids kept, folders nested, project privacy, videos queued for transcoding like uploads
	if f, err := e.q.GetFolder(ctx, f2); err != nil || f.ParentID == nil || *f.ParentID != f1 || f.TenantID != e.tenant.ID {
		t.Fatalf("folder %s: %+v %v", f2, f, err)
	}
	if f, _ := e.q.GetFolder(ctx, p1); f.Kind != "project" || f.PrivacyType != "custom" || f.PrivacyDomains[0] != "lms.example.uz" {
		t.Fatalf("project: %+v", f)
	}
	if v, err := e.videos.GetAny(ctx, v2); err != nil || v.Status != "uploaded" || v.FolderID == nil || *v.FolderID != p1 || v.Description != "desc 2" {
		t.Fatalf("v2: %+v %v", v, err)
	}
	if n := e.count(t, `SELECT count(*) FROM river_job WHERE kind = 'transcode'`); n != 2 {
		t.Fatalf("transcode jobs %d", n)
	}
	if row, err := e.q.ResolveVideoPublicID(ctx, "3kAyiWTAZQKKZxg1GfjKvS"); err != nil || row.VideoID != v4 {
		t.Fatalf("base58 alias: %+v %v", row, err)
	}
	if e.count(t, `SELECT count(*) FROM videos WHERE id = $1`, v3) != 0 {
		t.Fatal("a not-downloadable video was created")
	}

	// second run: the download works again → v1 completes, everything else is skipped
	e.m.failV1 = false
	rep, err = e.im.Run(ctx, kinescopeimport.Options{TenantID: e.tenant.ID, Apply: true})
	if err != nil {
		t.Fatal(err)
	}
	st = statuses(rep)
	if st["video:"+v1] != "imported" || st["video:"+v2] != "skipped" || st["project:"+p1] != "skipped" || st["subtitle:"+sub1] != "imported" || st["poster:"+post1] != "imported" {
		t.Fatalf("second run: %v", st)
	}
	v, _ := e.videos.GetAny(ctx, v1)
	if v.Status != "uploaded" || v.FolderID == nil || *v.FolderID != f2 {
		t.Fatalf("v1 after resume: %+v", v)
	}
	if row, err := e.q.ResolveVideoPublicID(ctx, "199511994"); err != nil || row.VideoID != v1 {
		t.Fatalf("numeric alias: %+v %v", row, err)
	}
	if e.count(t, `SELECT count(*) FROM subtitle_tracks WHERE video_id = $1 AND language = 'ru'`, v1) != 1 ||
		e.count(t, `SELECT count(*) FROM posters WHERE video_id = $1 AND source = 'import' AND active`, v1) != 1 {
		t.Fatal("subtitle or poster not imported")
	}

	// third run: nothing left to do, nothing duplicated
	rep, err = e.im.Run(ctx, kinescopeimport.Options{TenantID: e.tenant.ID, Apply: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Counts["imported"] != 0 || rep.Counts["failed"] != 0 || rep.Counts["skipped"] != 9 {
		t.Fatalf("third run counts %v", rep.Counts)
	}
	if n := e.count(t, `SELECT count(*) FROM videos WHERE tenant_id = $1`, e.tenant.ID); n != 3 {
		t.Fatalf("videos %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM import_runs WHERE finished_at IS NOT NULL AND report IS NOT NULL`); n != 3 {
		t.Fatalf("runs %d", n)
	}
}

func TestCollisionStopsBeforeWriting(t *testing.T) {
	ctx := context.Background()
	for name, setup := range map[string]func(e *env, other db.Tenant){
		"video id used by another tenant": func(e *env, other db.Tenant) {
			if _, err := e.pool.Exec(ctx, `INSERT INTO videos (id, tenant_id, title) VALUES ($1, $2, 'theirs')`, v2, other.ID); err != nil {
				t.Fatal(err)
			}
		},
		"numeric alias used by another video": func(e *env, other db.Tenant) {
			var id string
			_ = e.pool.QueryRow(ctx, `INSERT INTO videos (tenant_id, title) VALUES ($1, 'x') RETURNING id`, other.ID).Scan(&id)
			if _, err := e.q.AddVideoAlias(ctx, db.AddVideoAliasParams{PublicID: "199511994", TenantID: other.ID, VideoID: id}); err != nil {
				t.Fatal(err)
			}
		},
		"project id is a folder elsewhere": func(e *env, other db.Tenant) {
			if _, err := e.pool.Exec(ctx, `INSERT INTO folders (id, tenant_id, name) VALUES ($1, $2, 'theirs')`, p2, other.ID); err != nil {
				t.Fatal(err)
			}
		},
		"same id already in this tenant, not from the import": func(e *env, _ db.Tenant) {
			if _, err := e.pool.Exec(ctx, `INSERT INTO videos (id, tenant_id, title) VALUES ($1, $2, 'mine')`, v4, e.tenant.ID); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			other, _ := e.q.CreateTenant(ctx, db.CreateTenantParams{Name: "Other", AllowedDomains: []string{}, MaxUploadBytes: 1 << 30,
				MaxDurationSeconds: 3600, StorageQuotaBytes: 1 << 40})
			setup(e, other)
			before := e.count(t, `SELECT count(*) FROM videos`) + e.count(t, `SELECT count(*) FROM folders`)
			rep, err := e.im.Run(ctx, kinescopeimport.Options{TenantID: e.tenant.ID, Apply: true})
			if !errors.Is(err, kinescopeimport.ErrCollision) || len(rep.Collisions) == 0 {
				t.Fatalf("err %v, collisions %v", err, rep.Collisions)
			}
			if after := e.count(t, `SELECT count(*) FROM videos`) + e.count(t, `SELECT count(*) FROM folders`); after != before ||
				e.count(t, `SELECT count(*) FROM import_items`) != 0 {
				t.Fatalf("something was written: %d → %d", before, after)
			}
		})
	}
}

func TestClient(t *testing.T) {
	e := newEnv(t)
	bad := kinescopeimport.NewClient(e.m.srv.URL, "00000000-0000-4000-8000-000000000000", 1000)
	bad.Sleep = func(time.Duration) {}
	_, err := bad.Projects(context.Background())
	var ae *kinescopeimport.APIError
	if !errors.As(err, &ae) || ae.Status != 401 || ae.Code != 100102 {
		t.Fatalf("wrong token: %v", err)
	}
	// rate limit: 2 req/s → the client waits about half a second between requests
	slow := kinescopeimport.NewClient(e.m.srv.URL, token, 2)
	var waits []time.Duration
	slow.Sleep = func(d time.Duration) { waits = append(waits, d); time.Sleep(d) }
	start := time.Now()
	for range 3 {
		if _, err := slow.Video(context.Background(), v4); err != nil {
			t.Fatal(err)
		}
	}
	if el := time.Since(start); el < 900*time.Millisecond {
		t.Fatalf("3 requests at 2/s took %s", el)
	}
}
