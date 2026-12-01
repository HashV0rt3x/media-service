package kinescopecompat_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"media-service/examples/kinescope-client/goclient"
	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/dbtest"
	"media-service/internal/fetch"
	"media-service/internal/kinescopecompat"
	"media-service/internal/queue"
	"media-service/internal/ratelimit"
	"media-service/internal/storage"
	"media-service/internal/tracks"
	"media-service/internal/transcode"
	"media-service/internal/video"
	"media-service/internal/webhook"
)

// TestSampleGoClient runs the sample client (written only from the Kinescope docs, no import of
// this repository) against our compat API and uploader hosts with real transcoding: only the
// base URLs and the token differ from a run against Kinescope.
func TestSampleGoClient(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	ctx := context.Background()
	pool := dbtest.New(t)
	store, err := storage.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	rq := &queue.River{}
	sealer, _ := webhook.NewSealer(bytes.Repeat([]byte{3}, 32))
	pub := &webhook.Publisher{Queue: rq, MaxAttempts: 2}
	videos := video.NewService(pool, rq, pub, 1<<30)
	trk := tracks.New(pool, store, pub, rq)
	tools, err := transcode.NewTools(ctx, 2, "veryfast")
	if err != nil {
		t.Fatal(err)
	}
	workers := river.NewWorkers()
	transcode.Register(workers, transcode.Deps{Pool: pool, Videos: videos, Tracks: trk, Store: store, Tools: tools, WorkDir: t.TempDir(),
		Timeouts: transcode.TimeoutPolicy{Min: time.Minute, Max: 3 * time.Minute, Factor: 3}, IncompleteTTL: time.Hour, Log: log,
		Fetch: fetch.New(true), Jobs: rq, MaxBytes: 1 << 30})
	river.AddWorker(workers, &webhook.Sender{Q: db.New(pool), Sealer: sealer, Client: webhook.NewHTTPClient(time.Second, true), RetryBase: time.Second, Log: log})
	rc, err := queue.NewWorker(pool, log, workers, queue.WorkerConfig{TranscodeWorkers: 2, WebhookWorkers: 1, JobTimeout: 3 * time.Minute, RescueStuckJobsAfter: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	rq.Client = rc.Client
	wctx, cancel := context.WithCancel(ctx)
	if err := rc.Client.Start(wctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sctx, sc := context.WithTimeout(context.Background(), 10*time.Second)
		defer sc()
		_ = rc.Client.StopAndCancel(sctx)
		cancel()
	})

	q := db.New(pool)
	tn, _ := q.CreateTenant(ctx, db.CreateTenantParams{Name: "MyRobo", AllowedDomains: []string{"myrobo.uz"}, MaxUploadBytes: 1 << 30,
		MaxDurationSeconds: 3600, StorageQuotaBytes: 1 << 40})
	tok, hash, _ := auth.NewCompatToken()
	if _, err := q.CreateCompatToken(ctx, db.CreateCompatTokenParams{TenantID: tn.ID, TokenHash: hash, Scopes: auth.AllCompatScopes}); err != nil {
		t.Fatal(err)
	}
	var uh http.Handler
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { uh.ServeHTTP(w, r) }))
	defer up.Close()
	d := kinescopecompat.Deps{Pool: pool, Videos: videos, Tracks: trk, Store: store, Links: auth.NewSecureLinker(strings.Repeat("s", 32)),
		Sealer: sealer, Jobs: rq, Tokens: auth.NewCompatTokenAuthenticator(q), Fetch: fetch.New(true), Uploads: store,
		PlayerBaseURL: playerBase, MediaBaseURL: mediaBase, UploaderBaseURL: up.URL, MaxUploadBytes: 1 << 30, LinkTTL: time.Hour,
		TokenLimit: ratelimit.New(1000, 1000), AuthFailLimit: ratelimit.New(1000, 1000), PublicLimit: ratelimit.New(1000, 1000)}
	api := httptest.NewServer(kinescopecompat.NewAPI(d))
	defer api.Close()
	if uh, err = kinescopecompat.NewUploader(d); err != nil {
		t.Fatal(err)
	}

	file, err := os.ReadFile(filepath.Join("..", "..", "testdata", "sample_small_noaudio.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	var steps bytes.Buffer
	res, err := goclient.Run(ctx, goclient.Config{API: api.URL, Uploader: up.URL, Token: tok, Video: file,
		Subtitle: []byte("1\n00:00:00,500 --> 00:00:01,500\nSalom!\n"), WaitReady: 3 * time.Minute, Log: &steps})
	t.Log("\n" + steps.String())
	if err != nil {
		t.Fatalf("sample client: %v", err)
	}
	if res.FinalStatus != "done" || !strings.HasPrefix(res.EmbedLink, playerBase+"/embed/") || len(res.Steps) < 12 ||
		!strings.HasPrefix(res.HLSLink, mediaBase+"/hls/") || !strings.HasSuffix(res.SubtitleURL, "/all.vtt") {
		t.Fatalf("result: %+v", res)
	}
	// it cleaned up after itself through the API
	if n, _ := q.CompatTenantFolders(ctx, tn.ID); len(n) != 0 {
		t.Fatalf("folders left: %d", len(n))
	}
}

// The sample client must stay independent of this repository.
func TestSampleClientImportsNothingOfOurs(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not in PATH")
	}
	cmd := exec.CommandContext(context.Background(), gobin, "list", "-deps", "media-service/examples/kinescope-client/goclient")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "media-service/") && line != "media-service/examples/kinescope-client/goclient" {
			t.Fatalf("goclient imports %s", line)
		}
	}
}
