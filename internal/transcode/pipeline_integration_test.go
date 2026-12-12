package transcode_test

import (
	"context"
	"errors"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"media-service/internal/db"
	"media-service/internal/dbtest"
	"media-service/internal/fetch"
	"media-service/internal/queue"
	"media-service/internal/storage"
	"media-service/internal/tracks"
	"media-service/internal/transcode"
	"media-service/internal/video"
)

type events struct {
	mu     sync.Mutex
	got    map[string][]string
	compat []string // "<video>:<status>" of forced compat statuses (replacements)
}

func (e *events) Publish(_ context.Context, _ pgx.Tx, _ string, ev video.Event) error {
	if ev.Type == video.EventStatusChanged { // internal (compat webhooks); native subscribers never see it
		if st, ok := ev.Data[video.DataCompatStatus].(string); ok {
			e.mu.Lock()
			e.compat = append(e.compat, ev.Video.ID+":"+st)
			e.mu.Unlock()
		}
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.got[ev.Video.ID] = append(e.got[ev.Video.ID], ev.Type)
	return nil
}

func (e *events) of(id string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.got[id]...)
}

type harness struct {
	tools  *transcode.Tools
	log    *slog.Logger
	pool   *pgxpool.Pool
	store  *storage.LocalFS
	videos *video.Service
	tracks *tracks.Service
	q      *queue.River
	ev     *events
	tenant db.Tenant
}

func newHarness(t *testing.T, rescueAfter time.Duration) *harness {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	pool := dbtest.New(t)
	store, err := storage.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tools, err := transcode.NewTools(context.Background(), 2, "veryfast")
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if testing.Verbose() {
		log = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	}
	h := &harness{tools: tools, log: log, pool: pool, store: store, q: &queue.River{}, ev: &events{got: map[string][]string{}}}
	h.videos = video.NewService(pool, h.q, h.ev, 1<<40)
	h.tracks = tracks.New(pool, store, h.ev, h.q)
	workers := river.NewWorkers()
	transcode.Register(workers, transcode.Deps{
		Pool: pool, Videos: h.videos, Tracks: h.tracks, Store: store, Tools: tools, WorkDir: t.TempDir(),
		Timeouts: transcode.TimeoutPolicy{Min: time.Minute, Max: 2 * time.Minute, Factor: 3}, IncompleteTTL: time.Hour, Log: log,
	})
	wc := queue.WorkerConfig{TranscodeWorkers: 2, WebhookWorkers: 1, JobTimeout: time.Minute, RescueStuckJobsAfter: 2 * time.Minute}
	if rescueAfter > 0 {
		wc.JobTimeout = rescueAfter / 2
		wc.RescueStuckJobsAfter = rescueAfter
	}
	rc, err := queue.NewWorker(pool, log, workers, wc)
	if err != nil {
		t.Fatal(err)
	}
	h.q.Client = rc.Client
	h.tenant, err = db.New(pool).CreateTenant(context.Background(), db.CreateTenantParams{
		Name: "t", AllowedDomains: []string{}, MaxUploadBytes: 1 << 30, MaxDurationSeconds: 3600, StorageQuotaBytes: 1 << 40,
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *harness) start(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	if err := h.q.Client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sctx, scancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer scancel()
		_ = h.q.Client.StopAndCancel(sctx)
		cancel()
	})
}

// upload simulates a finished resumable upload of a testdata file.
func (h *harness) upload(t *testing.T, file string) string {
	t.Helper()
	ctx := context.Background()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", file))
	if err != nil {
		t.Fatal(err)
	}
	v, err := h.videos.Create(ctx, h.tenant.ID, file, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.videos.BeginUpload(ctx, h.tenant.ID, v.ID, int64(len(b))); err != nil {
		t.Fatal(err)
	}
	if err := h.store.Put(ctx, storage.UploadKey(v.ID), strings.NewReader(string(b))); err != nil {
		t.Fatal(err)
	}
	if _, err := h.videos.CompleteUpload(ctx, v.ID, int64(len(b))); err != nil {
		t.Fatal(err)
	}
	return v.ID
}

func (h *harness) waitFinal(t *testing.T, ids []string, timeout time.Duration) map[string]db.Video {
	t.Helper()
	deadline := time.Now().Add(timeout)
	out := map[string]db.Video{}
	for time.Now().Before(deadline) {
		for _, id := range ids {
			v, err := h.videos.GetAny(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			if (v.Status == "ready" && !v.Partial) || v.Status == "failed" {
				out[id] = v
			}
		}
		if len(out) == len(ids) {
			return out
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("timeout: %d/%d videos finished", len(out), len(ids))
	return nil
}

func TestPipelineAllTestdata(t *testing.T) {
	h := newHarness(t, 0)
	cases := []struct {
		file       string
		wantStatus string
		renditions []string
		reason     string
	}{
		{"sample_720p.mp4", "ready", []string{"360p", "720p"}, ""},
		{"sample_1080p.mp4", "ready", []string{"360p", "720p", "1080p"}, ""},
		{"sample_vertical.mp4", "ready", []string{"360p", "720p", "1080p"}, ""},
		{"sample_rotated_phone.mov", "ready", []string{"360p", "720p"}, ""},
		{"sample_small_noaudio.mp4", "ready", []string{"360p"}, ""},
		{"corrupt.mp4", "failed", nil, "not a readable media file"},
		{"truncated.mp4", "failed", nil, "not a readable media file"},
		{"malicious_playlist.mp4", "failed", nil, "not a readable media file"},
	}
	ids := make([]string, len(cases))
	for i, c := range cases {
		ids[i] = h.upload(t, c.file)
	}
	h.start(t)
	final := h.waitFinal(t, ids, 4*time.Minute)

	ctx := context.Background()
	for i, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			id := ids[i]
			v := final[id]
			if v.Status != c.wantStatus {
				t.Fatalf("status %s (reason %v), want %s", v.Status, deref(v.FailureReason), c.wantStatus)
			}
			if c.wantStatus == "failed" {
				if !strings.Contains(deref(v.FailureReason), c.reason) {
					t.Fatalf("reason %q", deref(v.FailureReason))
				}
				if got := h.ev.of(id); len(got) != 1 || got[0] != video.EventFailed {
					t.Fatalf("events %v", got)
				}
				return
			}
			rs, _ := h.videos.Renditions(ctx, id)
			var names []string
			for _, r := range rs {
				if r.Status != "ready" {
					t.Fatalf("rendition %s status %s", r.Name, r.Status)
				}
				names = append(names, r.Name)
				for _, f := range []string{"index.m3u8", "init.mp4", "seg_00000.m4s"} {
					if ok, _ := h.store.Exists(ctx, storage.RenditionKey(id, r.Name, f)); !ok {
						t.Fatalf("missing %s/%s", r.Name, f)
					}
				}
			}
			if strings.Join(names, ",") != strings.Join(c.renditions, ",") {
				t.Fatalf("renditions %v, want %v", names, c.renditions)
			}
			rc, err := h.store.Open(ctx, storage.MasterPlaylistKey(id))
			if err != nil {
				t.Fatal(err)
			}
			master, _ := io.ReadAll(rc)
			_ = rc.Close()
			for _, n := range c.renditions {
				if !strings.Contains(string(master), n+"/index.m3u8") {
					t.Fatalf("master lacks %s:\n%s", n, master)
				}
			}
			if ok, _ := h.store.Exists(ctx, storage.PosterKey(id)); !ok || !v.HasPoster {
				t.Fatal("poster missing")
			}
			if v.DurationSeconds == nil || *v.DurationSeconds <= 0 || v.Width == nil {
				t.Fatal("source info missing")
			}
			// Fast publish: partial_ready strictly before ready when there is more than one rendition.
			want := []string{video.EventReady}
			if len(c.renditions) > 1 {
				want = []string{video.EventPartialReady, video.EventReady}
			}
			if got := h.ev.of(id); strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("events %v, want %v", got, want)
			}
		})
	}
}

// TestCrashedJobIsRescued simulates a worker that died mid-transcode: the job row is left in
// state "running" with an old attempt timestamp. A new worker must rescue and finish it.
func TestCrashedJobIsRescued(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for River's 30s rescuer interval")
	}
	h := newHarness(t, 3*time.Second)
	ctx := context.Background()
	id := h.upload(t, "sample_small_noaudio.mp4")
	// Pretend a previous worker picked it up, moved the video to processing, then crashed.
	if _, err := h.videos.StartProcessing(ctx, id); err != nil {
		t.Fatal(err)
	}
	tag, err := h.pool.Exec(ctx, `UPDATE river_job SET state='running', attempt=1, attempted_at=now()-interval '1 hour',
		attempted_by='{crashed-worker}' WHERE kind='transcode' AND args->>'video_id'=$1`, id)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("simulate crash: %v %d", err, tag.RowsAffected())
	}
	h.start(t)
	v := h.waitFinal(t, []string{id}, 90*time.Second)[id]
	if v.Status != "ready" {
		t.Fatalf("status %s %v", v.Status, deref(v.FailureReason))
	}
	var attempts int
	_ = h.pool.QueryRow(ctx, `SELECT attempt FROM river_job WHERE kind='transcode' AND args->>'video_id'=$1`, id).Scan(&attempts)
	if attempts < 2 {
		t.Fatalf("job attempt %d, want >= 2 (rescued)", attempts)
	}
}

func TestPurgeRemovesMedia(t *testing.T) {
	h := newHarness(t, 0)
	ctx := context.Background()
	id := h.upload(t, "sample_small_noaudio.mp4")
	h.start(t)
	h.waitFinal(t, []string{id}, time.Minute)
	if err := h.videos.Delete(ctx, h.tenant.ID, id); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		m, _ := h.store.Exists(ctx, storage.MasterPlaylistKey(id))
		u, _ := h.store.Exists(ctx, storage.UploadKey(id))
		if !m && !u {
			if got := h.ev.of(id); got[len(got)-1] != video.EventDeleted {
				t.Fatalf("events %v", got)
			}
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("media not purged")
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// worker builds a TranscodeWorker to call Work directly (no River client).
func (h *harness) worker(t *testing.T, tp transcode.TimeoutPolicy) *transcode.TranscodeWorker {
	return &transcode.TranscodeWorker{Pool: h.pool, Videos: h.videos, Tracks: h.tracks, Store: h.store, Tools: h.tools,
		WorkDir: t.TempDir(), Timeouts: tp, Log: h.log}
}

func job(id string, attempt, maxAttempts int) *river.Job[queue.TranscodeArgs] {
	return &river.Job[queue.TranscodeArgs]{
		JobRow: &rivertype.JobRow{ID: 1, Kind: "transcode", Attempt: attempt, MaxAttempts: maxAttempts},
		Args:   queue.TranscodeArgs{VideoID: id},
	}
}

func TestAdvisoryLockAndDuplicateJobs(t *testing.T) {
	h := newHarness(t, 0)
	ctx := context.Background()
	id := h.upload(t, "sample_720p.mp4")
	w := h.worker(t, transcode.TimeoutPolicy{Min: time.Minute, Max: 5 * time.Minute, Factor: 3})

	// Another worker holds the video's lock: this run must not touch the video and must snooze.
	release, ok, err := db.TryAdvisoryLock(ctx, h.pool, "transcode:"+id)
	if err != nil || !ok {
		t.Fatalf("lock: %v %v", ok, err)
	}
	err = w.Work(ctx, job(id, 1, 5))
	var snooze *river.JobSnoozeError
	if !errors.As(err, &snooze) {
		t.Fatalf("want JobSnoozeError while locked, got %v", err)
	}
	if v, _ := h.videos.GetAny(ctx, id); v.Status != "uploaded" {
		t.Fatalf("locked run changed status to %s", v.Status)
	}
	release()

	if err := w.Work(ctx, job(id, 2, 5)); err != nil {
		t.Fatal(err)
	}
	v, _ := h.videos.GetAny(ctx, id)
	if v.Status != "ready" || v.Partial {
		t.Fatalf("after run: %s partial=%v", v.Status, v.Partial)
	}
	before := len(h.ev.of(id))
	rs1, _ := h.videos.Renditions(ctx, id)

	// A duplicate job for an already-transcoded video is a successful no-op.
	if err := w.Work(ctx, job(id, 1, 5)); err != nil {
		t.Fatalf("duplicate job: %v", err)
	}
	rs2, _ := h.videos.Renditions(ctx, id)
	if len(h.ev.of(id)) != before || len(rs1) != len(rs2) || !rs1[0].UpdatedAt.Equal(rs2[0].UpdatedAt) {
		t.Fatal("duplicate job changed state")
	}
	// The lock was released after each run.
	release, ok, _ = db.TryAdvisoryLock(ctx, h.pool, "transcode:"+id)
	if !ok {
		t.Fatal("lock leaked")
	}
	release()
}

func TestTranscodeDeadline(t *testing.T) {
	h := newHarness(t, 0)
	ctx := context.Background()
	id := h.upload(t, "sample_1080p.mp4")
	tight := transcode.TimeoutPolicy{Min: 50 * time.Millisecond, Max: 50 * time.Millisecond, Factor: 0.0001}
	w := h.worker(t, tight)

	// Not the last attempt: error returned for retry, video stays processing.
	err := w.Work(ctx, job(id, 1, 3))
	if err == nil || !strings.Contains(err.Error(), "deadline") {
		t.Fatalf("want deadline error, got %v", err)
	}
	if v, _ := h.videos.GetAny(ctx, id); v.Status != "processing" {
		t.Fatalf("status %s, want processing (retryable)", v.Status)
	}
	// Last attempt: the video is failed with a reason naming the deadline.
	if err := w.Work(ctx, job(id, 3, 3)); err == nil {
		t.Fatal("want error on last attempt")
	}
	v, _ := h.videos.GetAny(ctx, id)
	if v.Status != "failed" || !strings.Contains(deref(v.FailureReason), "deadline") {
		t.Fatalf("status %s reason %q", v.Status, deref(v.FailureReason))
	}
	// A generous policy succeeds on a fresh video (sanity check of the same code path).
	id2 := h.upload(t, "sample_small_noaudio.mp4")
	if err := h.worker(t, transcode.TimeoutPolicy{Min: time.Minute, Max: 2 * time.Minute, Factor: 3}).Work(ctx, job(id2, 1, 3)); err != nil {
		t.Fatal(err)
	}
}

func TestMaintenancePurgesFailedSources(t *testing.T) {
	h := newHarness(t, 0)
	ctx := context.Background()
	id := h.upload(t, "corrupt.mp4")
	if _, err := h.videos.StartProcessing(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := h.videos.Fail(ctx, id, "bad"); err != nil {
		t.Fatal(err)
	}
	mw := &transcode.MaintenanceWorker{Videos: h.videos, Tracks: h.tracks, Store: h.store, IncompleteTTL: time.Hour, Log: h.log}
	run := func(at time.Time) {
		mw.Now = func() time.Time { return at }
		if err := mw.Work(ctx, &river.Job[queue.MaintenanceArgs]{JobRow: &rivertype.JobRow{ID: 9, Kind: "maintenance"}}); err != nil {
			t.Fatal(err)
		}
	}
	run(time.Now()) // too early: kept
	if ok, _ := h.store.Exists(ctx, storage.UploadKey(id)); !ok {
		t.Fatal("source of a recently failed video must be kept")
	}
	run(time.Now().Add(transcode.FailedSourceRetention + time.Hour))
	if ok, _ := h.store.Exists(ctx, storage.UploadKey(id)); ok {
		t.Fatal("source not purged")
	}
	v, _ := h.videos.GetAny(ctx, id)
	if v.SourcePurgedAt == nil || v.Status != "failed" {
		t.Fatalf("video %+v", v)
	}
}

// TestFramePoster: a compat "poster by time" renders one frame from the best rendition without
// touching the source, and a time past the end fails permanently (no retries).
func TestFramePoster(t *testing.T) {
	h := newHarness(t, 0)
	ctx := context.Background()
	id := h.upload(t, "sample_720p.mp4")
	h.start(t)
	v := h.waitFinal(t, []string{id}, 2*time.Minute)[id]
	if v.Status != "ready" {
		t.Fatalf("video %s", v.Status)
	}
	// the source may be gone: the frame comes from the HLS rendition
	if err := h.store.Delete(ctx, storage.UploadKey(id)); err != nil {
		t.Fatal(err)
	}
	q := db.New(h.pool)
	w := &transcode.PosterWorker{Pool: h.pool, Store: h.store, Tools: h.tools, WorkDir: t.TempDir(), Log: h.log}
	run := func(at float64) db.Poster {
		p, err := q.CreatePoster(ctx, db.CreatePosterParams{TenantID: h.tenant.ID, VideoID: id, Source: transcode.PosterSourceFrame, FromTime: at})
		if err != nil {
			t.Fatal(err)
		}
		_ = w.Work(ctx, &river.Job[queue.PosterArgs]{JobRow: &rivertype.JobRow{ID: 2, Kind: "poster", Attempt: 1, MaxAttempts: 3},
			Args: queue.PosterArgs{PosterID: p.ID}})
		p, _ = q.GetPoster(ctx, p.ID)
		return p
	}
	ok := run(*v.DurationSeconds / 2)
	if ok.Status != "done" || ok.StorageKey == nil || *ok.StorageKey != storage.ExtraPosterKey(id, ok.ID) {
		t.Fatalf("poster: %+v", ok)
	}
	f, err := h.store.Open(ctx, *ok.StorageKey)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.DecodeConfig(f)
	_ = f.Close()
	if err != nil || img.Width < 640 {
		t.Fatalf("poster image: %+v %v", img, err)
	}
	bad := run(*v.DurationSeconds + 5)
	if bad.Status != "error" || bad.FailureReason == nil || !strings.Contains(*bad.FailureReason, "beyond the video duration") {
		t.Fatalf("poster past the end: %+v", bad)
	}
}

// TestURLImport: X-Video-URL downloads the file and continues like a finished upload.
func TestURLImport(t *testing.T) {
	h := newHarness(t, 0)
	ctx := context.Background()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "sample_small_noaudio.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/lesson.mp4" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	}))
	defer srv.Close()
	q := db.New(h.pool)
	w := &transcode.ImportWorker{Pool: h.pool, Videos: h.videos, Tracks: h.tracks, Store: h.store, Fetch: fetch.New(true),
		Jobs: h.q, MaxBytes: 1 << 30, Log: h.log}
	run := func(url string) db.Video {
		v, _ := h.videos.Create(ctx, h.tenant.ID, "imported", nil)
		up, err := q.CreateCompatUpload(ctx, db.CreateCompatUploadParams{TenantID: h.tenant.ID, VideoID: v.ID, SourceUrl: &url, ExpiresAt: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		_ = w.Work(ctx, &river.Job[queue.URLImportArgs]{JobRow: &rivertype.JobRow{ID: 3, Kind: "url_import", Attempt: 1, MaxAttempts: 3},
			Args: queue.URLImportArgs{UploadID: up.ID}})
		v, _ = h.videos.GetAny(ctx, v.ID)
		return v
	}
	ok := run(srv.URL + "/lesson.mp4")
	if ok.Status != "uploaded" || ok.SourceSizeBytes == nil || *ok.SourceSizeBytes != int64(len(data)) {
		t.Fatalf("imported video: %+v", ok)
	}
	h.start(t)
	if v := h.waitFinal(t, []string{ok.ID}, time.Minute)[ok.ID]; v.Status != "ready" {
		t.Fatalf("imported video did not play: %s", v.Status)
	}
	missing := run(srv.URL + "/missing.mp4")
	if missing.Status != "failed" || missing.FailureReason == nil || !strings.Contains(*missing.FailureReason, "HTTP 404") {
		t.Fatalf("404 source: %+v", missing)
	}
}

// TestReplace: a replacement is encoded into v1/ while version 0 keeps playing, then the video
// switches in one step (contract §11.3); a broken replacement leaves the video as it was.
func TestReplace(t *testing.T) {
	h := newHarness(t, 0)
	ctx := context.Background()
	id := h.upload(t, "sample_720p.mp4")
	h.start(t)
	before := h.waitFinal(t, []string{id}, 2*time.Minute)[id]
	q := db.New(h.pool)
	w := &transcode.ReplaceWorker{Pool: h.pool, Tracks: h.tracks, Store: h.store, Tools: h.tools, WorkDir: t.TempDir(),
		Timeouts: transcode.TimeoutPolicy{Min: time.Minute, Max: 2 * time.Minute, Factor: 3}, Log: h.log}
	replace := func(file string, version int32) error {
		b, err := os.ReadFile(filepath.Join("..", "..", "testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := q.StartReplacement(ctx, db.StartReplacementParams{VideoID: id, TenantID: h.tenant.ID, Version: version}); err != nil {
			t.Fatal(err)
		}
		if err := h.store.Put(ctx, storage.UploadKey(id), strings.NewReader(string(b))); err != nil {
			t.Fatal(err)
		}
		if err := q.SetReplacementStatus(ctx, db.SetReplacementStatusParams{VideoID: id, Status: "processing"}); err != nil {
			t.Fatal(err)
		}
		return w.Work(ctx, &river.Job[queue.ReplaceArgs]{JobRow: &rivertype.JobRow{ID: 4, Kind: "replace", Attempt: 1, MaxAttempts: 3},
			Args: queue.ReplaceArgs{VideoID: id, Version: version}})
	}
	// broken file: rejected, nothing changes
	if err := replace("corrupt.mp4", 1); err == nil {
		t.Fatal("corrupt replacement accepted")
	}
	if v, _ := h.videos.GetAny(ctx, id); v.Version != 0 || v.Status != "ready" {
		t.Fatalf("after failed replace: %+v", v)
	}
	if _, err := q.GetReplacement(ctx, id); err == nil {
		t.Fatal("failed replacement still pending")
	}
	// good file
	if err := replace("sample_small_noaudio.mp4", 1); err != nil {
		t.Fatal(err)
	}
	v, _ := h.videos.GetAny(ctx, id)
	if v.Version != 1 || v.Status != "ready" || v.Partial || v.AudioLayout != "muxed" || *v.DurationSeconds == *before.DurationSeconds {
		t.Fatalf("after replace: %+v", v)
	}
	master, err := h.store.Open(ctx, storage.MasterPlaylistKey(id))
	if err != nil {
		t.Fatal(err)
	}
	mb, _ := io.ReadAll(master)
	_ = master.Close()
	if !strings.Contains(string(mb), "v1/") {
		t.Fatalf("master does not point at v1:\n%s", mb)
	}
	rs, _ := h.videos.Renditions(ctx, id)
	for _, r := range rs {
		if ok, _ := h.store.Exists(ctx, storage.VersionedRenditionKey(id, 1, r.Name, "index.m3u8")); !ok || r.Status != "ready" {
			t.Fatalf("rendition %s of v1: %+v", r.Name, r)
		}
	}
	// the old directories stay until the grace period (players holding the old master)
	if ok, _ := h.store.Exists(ctx, storage.RenditionKey(id, "360p", "index.m3u8")); !ok {
		t.Fatal("old rendition removed immediately")
	}
	var garbage int
	_ = h.pool.QueryRow(ctx, `SELECT count(*) FROM track_garbage WHERE prefix LIKE $1`, "videos/"+id+"/%").Scan(&garbage)
	if garbage == 0 {
		t.Fatal("old renditions not scheduled for removal")
	}
	h.ev.mu.Lock()
	compat := strings.Join(h.ev.compat, " ")
	h.ev.mu.Unlock()
	if compat != id+":error "+id+":done" {
		t.Fatalf("compat statuses %q", compat)
	}
}

// TestSprites: a video that becomes fully ready gets its hover-preview frames by itself (a job
// enqueued with the state change); a job for another version does nothing; the backfill query
// finds videos without current frames.
func TestSprites(t *testing.T) {
	h := newHarness(t, 0)
	ctx := context.Background()
	id := h.upload(t, "sample_720p.mp4")
	q := db.New(h.pool)
	missing := func() []string {
		rows, err := q.VideosMissingSprites(ctx, db.VideosMissingSpritesParams{After: "00000000-0000-0000-0000-000000000000", Lim: 10})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
		return ids
	}
	h.start(t)
	v := h.waitFinal(t, []string{id}, 2*time.Minute)[id]
	if v.Status != "ready" || v.Partial {
		t.Fatalf("video %s partial=%v", v.Status, v.Partial)
	}
	deadline := time.Now().Add(time.Minute)
	for {
		if v, _ = q.GetVideo(ctx, id); v.SpriteVersion != nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if v.SpriteVersion == nil || *v.SpriteVersion != 0 || v.SpriteCount == nil {
		t.Fatalf("sprites not recorded: version=%v count=%v", v.SpriteVersion, v.SpriteCount)
	}
	n, _ := transcode.SpritePlan(*v.DurationSeconds)
	if c := int(*v.SpriteCount); c < 1 || c > n {
		t.Fatalf("%d frames, plan %d", c, n)
	}
	f, err := h.store.Open(ctx, storage.SpritesKey(id, 0, "sprite.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(f)
	_ = f.Close()
	cols := min(int(*v.SpriteCount), transcode.SpriteCols)
	rows := (int(*v.SpriteCount) + cols - 1) / cols
	if err != nil || cfg.Width != cols*transcode.SpriteW || cfg.Height != rows*transcode.SpriteH {
		t.Fatalf("sheet %dx%d (%v), want %dx%d", cfg.Width, cfg.Height, err, cols*transcode.SpriteW, rows*transcode.SpriteH)
	}
	vf, err := h.store.Open(ctx, storage.SpritesKey(id, 0, "thumbs.vtt"))
	if err != nil {
		t.Fatal(err)
	}
	vtt, _ := io.ReadAll(vf)
	_ = vf.Close()
	if !strings.HasPrefix(string(vtt), "WEBVTT") || strings.Count(string(vtt), "-->") != int(*v.SpriteCount) {
		t.Fatalf("index:\n%s", vtt)
	}
	if ids := missing(); len(ids) != 0 {
		t.Fatalf("backfill would redo %v", ids)
	}
	// a job for a version the video does not have: nothing happens
	w := &transcode.SpritesWorker{Pool: h.pool, Store: h.store, Tools: h.tools, WorkDir: t.TempDir(), Log: h.log}
	if err := w.Work(ctx, &river.Job[queue.SpritesArgs]{JobRow: &rivertype.JobRow{ID: 5, Kind: "sprites", Attempt: 1, MaxAttempts: 3},
		Args: queue.SpritesArgs{VideoID: id, Version: 7}}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := h.store.Exists(ctx, storage.SpritesKey(id, 7, "sprite.jpg")); ok {
		t.Fatal("frames written for a version the video does not have")
	}
	// frames of an old version do not count: the backfill picks the video up again
	if _, err := h.pool.Exec(ctx, `UPDATE videos SET version = 1 WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if ids := missing(); len(ids) != 1 || ids[0] != id {
		t.Fatalf("backfill after a version change: %v", ids)
	}
}
