package transcode_test

import (
	"context"
	"io"
	"log/slog"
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

	"media-service/internal/db"
	"media-service/internal/dbtest"
	"media-service/internal/queue"
	"media-service/internal/storage"
	"media-service/internal/transcode"
	"media-service/internal/video"
)

type events struct {
	mu  sync.Mutex
	got map[string][]string
}

func (e *events) Publish(_ context.Context, _ pgx.Tx, _ string, ev video.Event) error {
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
	pool   *pgxpool.Pool
	store  *storage.LocalFS
	videos *video.Service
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
	h := &harness{pool: pool, store: store, q: &queue.River{}, ev: &events{got: map[string][]string{}}}
	h.videos = video.NewService(pool, h.q, h.ev, 1<<40)
	workers := river.NewWorkers()
	transcode.Register(workers, transcode.Deps{
		Videos: h.videos, Store: store, Tools: tools, WorkDir: t.TempDir(),
		JobTimeout: 2 * time.Minute, IncompleteTTL: time.Hour, Log: log,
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
