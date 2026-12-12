package video_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"media-service/internal/db"
	"media-service/internal/dbtest"
	"media-service/internal/video"
)

type recorder struct {
	mu      sync.Mutex
	events  []string // native events (what webhook subscribers can receive)
	changes []string // internal video.status_changed: "previous→new"
	jobs    []string
	fail    bool
}

func (r *recorder) Publish(_ context.Context, _ pgx.Tx, _ string, ev video.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ev.Type == video.EventStatusChanged {
		prev, _ := ev.Data["previous"].(video.State)
		r.changes = append(r.changes, fmt.Sprintf("%s/%v→%s/%v", prev.Status, prev.Partial, ev.Video.Status, ev.Video.Partial))
		return nil
	}
	r.events = append(r.events, ev.Type)
	return nil
}

func (r *recorder) EnqueueTranscode(_ context.Context, _ pgx.Tx, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail {
		return errors.New("queue down")
	}
	r.jobs = append(r.jobs, "transcode:"+id)
	return nil
}

func (r *recorder) EnqueuePurge(_ context.Context, _ pgx.Tx, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.jobs = append(r.jobs, "purge:"+id)
	return nil
}

func (r *recorder) EnqueueSprites(_ context.Context, _ pgx.Tx, id string, version int32) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.jobs = append(r.jobs, fmt.Sprintf("sprites:%s:%d", id, version))
	return nil
}

func newTenant(t *testing.T, q *db.Queries, maxUpload, quota int64) db.Tenant {
	t.Helper()
	tn, err := q.CreateTenant(context.Background(), db.CreateTenantParams{
		Name: "t", AllowedDomains: []string{}, MaxUploadBytes: maxUpload, MaxDurationSeconds: 3600, StorageQuotaBytes: quota,
	})
	if err != nil {
		t.Fatal(err)
	}
	return tn
}

func ptr[T any](v T) *T { return &v }

func TestServiceLifecycle(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.New(t)
	rec := &recorder{}
	svc := video.NewService(pool, rec, rec, 1<<40)
	tn := newTenant(t, db.New(pool), 1000, 10_000)

	v, err := svc.Create(ctx, tn.ID, "lesson 1", ptr[int64](500))
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != "created" {
		t.Fatalf("status %s", v.Status)
	}
	if _, err := svc.Publish(ctx, v.ID, false); !errors.Is(err, video.ErrInvalidTransition) {
		t.Fatalf("created→ready must be rejected, got %v", err)
	}
	if _, err := svc.BeginUpload(ctx, "00000000-0000-0000-0000-000000000000", v.ID, 500); !errors.Is(err, video.ErrNotFound) {
		t.Fatalf("other tenant must not see the video, got %v", err)
	}
	if _, err := svc.BeginUpload(ctx, tn.ID, v.ID, 600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.BeginUpload(ctx, tn.ID, v.ID, 600); !errors.Is(err, video.ErrUploadStarted) {
		t.Fatalf("second upload must fail, got %v", err)
	}
	v, err = svc.CompleteUpload(ctx, v.ID, 600)
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != "uploaded" || len(rec.jobs) != 1 || rec.jobs[0] != "transcode:"+v.ID {
		t.Fatalf("after upload: %s jobs=%v", v.Status, rec.jobs)
	}
	if v, err = svc.StartProcessing(ctx, v.ID); err != nil || v.Status != "processing" {
		t.Fatalf("start processing: %v %s", err, v.Status)
	}
	// Retried job: StartProcessing is idempotent.
	if v, err = svc.StartProcessing(ctx, v.ID); err != nil || v.Status != "processing" {
		t.Fatalf("restart processing: %v %s", err, v.Status)
	}
	if v, err = svc.Publish(ctx, v.ID, true); err != nil || !v.Partial || v.ReadyAt == nil {
		t.Fatalf("partial publish: %v %+v", err, v)
	}
	if v, err = svc.StartProcessing(ctx, v.ID); err != nil || !v.Partial {
		t.Fatalf("resume on partial: %v %+v", err, v)
	}
	if v, err = svc.Publish(ctx, v.ID, false); err != nil || v.Partial || v.Status != "ready" {
		t.Fatalf("full publish: %v %+v", err, v)
	}
	if _, err := svc.Fail(ctx, v.ID, "late failure"); !errors.Is(err, video.ErrInvalidTransition) {
		t.Fatalf("ready→failed must be rejected, got %v", err)
	}
	if err := svc.Delete(ctx, tn.ID, v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(ctx, tn.ID, v.ID); !errors.Is(err, video.ErrNotFound) {
		t.Fatalf("deleted video visible: %v", err)
	}
	if err := svc.Delete(ctx, tn.ID, v.ID); !errors.Is(err, video.ErrNotFound) {
		t.Fatalf("double delete: %v", err)
	}
	// every transition also emits the internal status change with the previous state (Phase 14)
	wantChanges := []string{"created/false→uploading/false", "uploading/false→uploaded/false", "uploaded/false→processing/false",
		"processing/false→ready/true", "ready/true→ready/false"}
	if strings.Join(rec.changes, " ") != strings.Join(wantChanges, " ") {
		t.Fatalf("status changes %v, want %v", rec.changes, wantChanges)
	}
	want := []string{video.EventPartialReady, video.EventReady, video.EventDeleted}
	if len(rec.events) != len(want) {
		t.Fatalf("events %v, want %v", rec.events, want)
	}
	for i := range want {
		if rec.events[i] != want[i] {
			t.Fatalf("events %v, want %v", rec.events, want)
		}
	}
}

func TestServiceFailAndRollback(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.New(t)
	rec := &recorder{}
	svc := video.NewService(pool, rec, rec, 1<<40)
	tn := newTenant(t, db.New(pool), 1000, 10_000)

	v, _ := svc.Create(ctx, tn.ID, "x", nil)
	_, _ = svc.BeginUpload(ctx, tn.ID, v.ID, 100)

	// If enqueueing fails, the status change must roll back (transactional enqueue).
	rec.fail = true
	if _, err := svc.CompleteUpload(ctx, v.ID, 100); err == nil {
		t.Fatal("expected error")
	}
	got, _ := svc.GetAny(ctx, v.ID)
	if got.Status != "uploading" {
		t.Fatalf("status after failed enqueue = %s, want uploading", got.Status)
	}
	rec.fail = false
	_, _ = svc.CompleteUpload(ctx, v.ID, 100)
	_, _ = svc.StartProcessing(ctx, v.ID)
	got, err := svc.Fail(ctx, v.ID, "not a video")
	if err != nil || got.Status != "failed" || got.FailureReason == nil || *got.FailureReason != "not a video" {
		t.Fatalf("fail: %v %+v", err, got)
	}
	if _, err := svc.StartProcessing(ctx, v.ID); !errors.Is(err, video.ErrInvalidTransition) {
		t.Fatalf("failed→processing must be rejected, got %v", err)
	}
	if rec.events[len(rec.events)-1] != video.EventFailed {
		t.Fatalf("events %v", rec.events)
	}
}

func TestServiceLimits(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.New(t)
	svc := video.NewService(pool, nil, nil, 5000)
	tn := newTenant(t, db.New(pool), 1000, 1500)

	tests := []struct {
		name    string
		size    *int64
		wantErr error
	}{
		{"over per-file limit", ptr[int64](1001), video.ErrTooLarge},
		{"non-positive", ptr[int64](0), video.ErrInvalidArgument},
		{"fits", ptr[int64](1000), nil},
		{"over quota", ptr[int64](600), video.ErrQuotaExceeded},
		{"fits remaining", ptr[int64](500), nil},
		{"unknown size but quota full", nil, video.ErrQuotaExceeded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := svc.Create(ctx, tn.ID, "x", tt.size)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("got %v, want %v", err, tt.wantErr)
			}
		})
	}

	// BeginUpload re-checks with the real size, replacing the declared one.
	tn2 := newTenant(t, db.New(pool), 1000, 1000)
	v, err := svc.Create(ctx, tn2.ID, "x", ptr[int64](100))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.BeginUpload(ctx, tn2.ID, v.ID, 1001); !errors.Is(err, video.ErrTooLarge) {
		t.Fatalf("got %v", err)
	}
	if _, err := svc.BeginUpload(ctx, tn2.ID, v.ID, 1000); err != nil {
		t.Fatalf("replacing declared size should fit: %v", err)
	}
}

func TestServiceListPagination(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.New(t)
	svc := video.NewService(pool, nil, nil, 1<<40)
	tn := newTenant(t, db.New(pool), 1000, 1<<40)
	other := newTenant(t, db.New(pool), 1000, 1<<40)
	for i := 0; i < 5; i++ {
		if _, err := svc.Create(ctx, tn.ID, "v", nil); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = svc.Create(ctx, other.ID, "other", nil)

	seen := map[string]bool{}
	cursor := ""
	pages := 0
	for {
		vs, next, err := svc.List(ctx, tn.ID, cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, v := range vs {
			if v.TenantID != tn.ID || seen[v.ID] {
				t.Fatalf("bad row %+v", v)
			}
			seen[v.ID] = true
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if len(seen) != 5 || pages != 3 {
		t.Fatalf("seen %d in %d pages", len(seen), pages)
	}
	if _, _, err := svc.List(ctx, tn.ID, "garbage!", 2); !errors.Is(err, video.ErrInvalidCursor) {
		t.Fatalf("bad cursor: %v", err)
	}
}

func TestRetryTranscode(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.New(t)
	rec := &recorder{}
	svc := video.NewService(pool, rec, rec, 1<<40)
	tn := newTenant(t, db.New(pool), 1000, 10_000)
	v, _ := svc.Create(ctx, tn.ID, "x", nil)

	if _, err := svc.RetryTranscode(ctx, v.ID, true); !errors.Is(err, video.ErrInvalidTransition) {
		t.Fatalf("retry of a created video: %v", err)
	}
	_, _ = svc.BeginUpload(ctx, tn.ID, v.ID, 10)
	_, _ = svc.CompleteUpload(ctx, v.ID, 10)
	_, _ = svc.StartProcessing(ctx, v.ID)
	_, _ = svc.Fail(ctx, v.ID, "boom")

	if _, err := svc.RetryTranscode(ctx, v.ID, false); !errors.Is(err, video.ErrSourceMissing) {
		t.Fatalf("retry without source: %v", err)
	}
	jobsBefore := len(rec.jobs)
	got, err := svc.RetryTranscode(ctx, v.ID, true)
	if err != nil || got.Status != "uploaded" || got.FailureReason != nil {
		t.Fatalf("retry: %v %+v", err, got)
	}
	if len(rec.jobs) != jobsBefore+1 {
		t.Fatalf("no job enqueued")
	}
	// processing (stuck) -> re-enqueue only
	_, _ = svc.StartProcessing(ctx, v.ID)
	if got, err := svc.RetryTranscode(ctx, v.ID, true); err != nil || got.Status != "processing" {
		t.Fatalf("retry processing: %v %s", err, got.Status)
	}
	_, _ = svc.Publish(ctx, v.ID, false)
	if _, err := svc.RetryTranscode(ctx, v.ID, true); !errors.Is(err, video.ErrInvalidTransition) {
		t.Fatalf("retry of a ready video: %v", err)
	}
}

func TestCreateInFolderAndDuplicates(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.New(t)
	q := db.New(pool)
	rec := &recorder{}
	svc := video.NewService(pool, rec, rec, 1<<40)
	a, b := newTenant(t, q, 1<<30, 1<<40), newTenant(t, q, 1<<30, 1<<40)
	fa, err := q.CreateFolder(ctx, db.CreateFolderParams{TenantID: a.ID, Name: "A"})
	if err != nil {
		t.Fatal(err)
	}
	fb, _ := q.CreateFolder(ctx, db.CreateFolderParams{TenantID: b.ID, Name: "B"})
	size := ptr[int64](10)

	v1, _, err := svc.CreateIn(ctx, video.CreateParams{TenantID: a.ID, FolderID: &fa.ID, Title: "intro", SizeBytes: size, OnDuplicate: video.DuplicateReject})
	if err != nil || v1.FolderID == nil || *v1.FolderID != fa.ID {
		t.Fatalf("create in folder: %+v %v", v1, err)
	}
	tests := []struct {
		name      string
		p         video.CreateParams
		wantErr   error
		wantTitle string
	}{
		{"reject duplicate", video.CreateParams{TenantID: a.ID, FolderID: &fa.ID, Title: "intro", OnDuplicate: video.DuplicateReject}, video.ErrDuplicate, ""},
		{"same title in the root is fine", video.CreateParams{TenantID: a.ID, Title: "intro", OnDuplicate: video.DuplicateReject}, nil, "intro"},
		{"keep both", video.CreateParams{TenantID: a.ID, FolderID: &fa.ID, Title: "intro", OnDuplicate: video.DuplicateKeep}, nil, "intro (2)"},
		{"keep both again", video.CreateParams{TenantID: a.ID, FolderID: &fa.ID, Title: "intro", OnDuplicate: video.DuplicateKeep}, nil, "intro (3)"},
		{"allow (public API)", video.CreateParams{TenantID: a.ID, FolderID: &fa.ID, Title: "intro"}, nil, "intro"},
		{"unknown mode", video.CreateParams{TenantID: a.ID, FolderID: &fa.ID, Title: "intro", OnDuplicate: "merge"}, video.ErrInvalidArgument, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.p.SizeBytes = size
			v, _, err := svc.CreateIn(ctx, tc.p)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if err == nil && v.Title != tc.wantTitle {
				t.Fatalf("title = %q, want %q", v.Title, tc.wantTitle)
			}
		})
	}
	// replace soft-deletes every live "intro" in the folder (here two) and emits delete events/purges
	v, replaced, err := svc.CreateIn(ctx, video.CreateParams{TenantID: a.ID, FolderID: &fa.ID, Title: "intro", SizeBytes: size, OnDuplicate: video.DuplicateReplace})
	if err != nil || len(replaced) != 2 {
		t.Fatalf("replace: %v %v", replaced, err)
	}
	if old, _ := svc.GetAny(ctx, v1.ID); old.DeletedAt == nil {
		t.Fatal("old video not deleted")
	}
	if ids, _ := q.FindVideosByTitle(ctx, db.FindVideosByTitleParams{TenantID: a.ID, FolderID: &fa.ID, Title: "intro"}); len(ids) != 1 || ids[0] != v.ID {
		t.Fatalf("after replace: %v", ids)
	}
	// the database refuses a folder of another tenant
	if _, _, err := svc.CreateIn(ctx, video.CreateParams{TenantID: a.ID, FolderID: &fb.ID, Title: "x", SizeBytes: size}); err == nil {
		t.Fatal("video created in another tenant's folder")
	}
	// and a parent folder of another tenant
	if _, err := q.CreateFolder(ctx, db.CreateFolderParams{TenantID: a.ID, ParentID: &fb.ID, Name: "x"}); err == nil {
		t.Fatal("folder created under another tenant's folder")
	}
}
