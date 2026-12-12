package video

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"media-service/internal/db"
)

// Errors returned by the service.
var (
	ErrNotFound        = errors.New("video not found")
	ErrDeleted         = errors.New("video deleted")
	ErrTooLarge        = errors.New("upload exceeds the maximum allowed size")
	ErrQuotaExceeded   = errors.New("tenant storage quota exceeded")
	ErrUploadStarted   = errors.New("upload already started for this video")
	ErrInvalidCursor   = errors.New("invalid pagination cursor")
	ErrInvalidArgument = errors.New("invalid argument")
	ErrDuplicate       = errors.New("a video with this title already exists in the folder")
	ErrUploadFinished  = errors.New("upload already finished")
)

// Webhook event types emitted on lifecycle changes.
const (
	EventPartialReady = "video.partial_ready"
	EventReady        = "video.ready"
	EventFailed       = "video.failed"
	EventDeleted      = "video.deleted"
	// EventTracksUpdated: an audio track or subtitle was added, changed, removed, finished
	// or failed (Data carries the current track lists).
	EventTracksUpdated = "video.tracks_updated"
	// EventStatusChanged is internal (not subscribable by native endpoints): published on every
	// state transition so the compatibility API can send its own status webhooks. Data carries
	// "previous" (State).
	EventStatusChanged = "video.status_changed"
)

// Data keys of an EventStatusChanged that reports the outcome of a file replacement: the compat
// status to send regardless of the (unchanged) video state, and an optional message.
const (
	DataCompatStatus  = "compat_status"
	DataCompatMessage = "compat_message"
)

// Event is a lifecycle event published inside the transaction that caused it.
type Event struct {
	Type  string
	Video db.Video
	Data  map[string]any // extra top-level payload fields (e.g. "tracks")
}

// Jobs schedules background work inside the caller's transaction (transactional enqueue).
type Jobs interface {
	EnqueueTranscode(ctx context.Context, tx pgx.Tx, videoID string) error
	EnqueuePurge(ctx context.Context, tx pgx.Tx, videoID string) error
	EnqueueSprites(ctx context.Context, tx pgx.Tx, videoID string, version int32) error
}

// Events publishes lifecycle events (webhooks) inside the caller's transaction.
type Events interface {
	Publish(ctx context.Context, tx pgx.Tx, tenantID string, ev Event) error
}

// Service owns every video state change.
type Service struct {
	pool           *pgxpool.Pool
	q              *db.Queries
	jobs           Jobs
	events         Events
	globalMaxBytes int64
}

// NewService returns a Service. jobs and events may be nil (no-op), e.g. in tests or the CLI.
func NewService(pool *pgxpool.Pool, jobs Jobs, events Events, globalMaxUploadBytes int64) *Service {
	return &Service{pool: pool, q: db.New(pool), jobs: jobs, events: events, globalMaxBytes: globalMaxUploadBytes}
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// Create registers a new video for tenantID. sizeBytes is the declared upload size, if known;
// it is checked against the per-file limit and the tenant's storage quota.
func (s *Service) Create(ctx context.Context, tenantID, title string, sizeBytes *int64) (db.Video, error) {
	v, _, err := s.CreateIn(ctx, CreateParams{TenantID: tenantID, Title: title, SizeBytes: sizeBytes})
	return v, err
}

// OnDuplicate says what CreateIn does when the folder already has a video with the same title.
type OnDuplicate string

const (
	DuplicateAllow   OnDuplicate = ""        // no check (public API: titles need not be unique)
	DuplicateReject  OnDuplicate = "reject"  // ErrDuplicate
	DuplicateReplace OnDuplicate = "replace" // soft-delete the existing video(s), then create
	DuplicateKeep    OnDuplicate = "keep"    // create with a free title: "name (2)", "name (3)", …
)

// CreateParams describe a new video. FolderID must belong to TenantID (the database enforces
// it with a composite foreign key).
type CreateParams struct {
	ID          *string // optional: keep an existing id (importer); nil = new random id
	TenantID    string
	FolderID    *string
	Title       string
	SizeBytes   *int64
	OnDuplicate OnDuplicate
}

// CreateIn registers a new video, optionally in a folder, with duplicate-title handling. The
// duplicate check runs after the tenant row is locked (checkLimits), so concurrent uploads of
// the same name into a folder are serialised. It returns the IDs of replaced videos.
func (s *Service) CreateIn(ctx context.Context, p CreateParams) (db.Video, []string, error) {
	title, tenantID, sizeBytes := p.Title, p.TenantID, p.SizeBytes
	if len(title) > 500 {
		return db.Video{}, nil, fmt.Errorf("%w: title longer than 500 bytes", ErrInvalidArgument)
	}
	if sizeBytes != nil && *sizeBytes <= 0 {
		return db.Video{}, nil, fmt.Errorf("%w: size_bytes must be positive", ErrInvalidArgument)
	}
	var v db.Video
	var replaced []string
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var size int64
		if sizeBytes != nil {
			size = *sizeBytes
		}
		if err := s.checkLimits(ctx, q, tenantID, size, 0); err != nil {
			return err
		}
		if p.OnDuplicate != DuplicateAllow {
			dups, err := q.FindVideosByTitle(ctx, db.FindVideosByTitleParams{TenantID: tenantID, FolderID: p.FolderID, Title: title})
			if err != nil {
				return err
			}
			if len(dups) > 0 {
				switch p.OnDuplicate {
				case DuplicateReject:
					return ErrDuplicate
				case DuplicateReplace:
					for _, id := range dups {
						if err := s.deleteTx(ctx, tx, tenantID, id); err != nil {
							return err
						}
						replaced = append(replaced, id)
					}
				case DuplicateKeep:
					if title, err = freeTitle(ctx, q, tenantID, p.FolderID, title); err != nil {
						return err
					}
				default:
					return fmt.Errorf("%w: on_duplicate %q", ErrInvalidArgument, p.OnDuplicate)
				}
			}
		}
		var err error
		v, err = q.CreateVideo(ctx, db.CreateVideoParams{ID: p.ID, TenantID: tenantID, Title: title, UploadSizeBytes: sizeBytes, FolderID: p.FolderID})
		if err != nil {
			return fmt.Errorf("create video: %w", err)
		}
		return nil
	})
	return v, replaced, err
}

// freeTitle returns "title (n)" with the smallest n ≥ 2 not used in the folder.
func freeTitle(ctx context.Context, q *db.Queries, tenantID string, folderID *string, title string) (string, error) {
	taken, err := q.TitlesLike(ctx, db.TitlesLikeParams{TenantID: tenantID, FolderID: folderID, Prefix: title + " ("})
	if err != nil {
		return "", err
	}
	used := map[string]bool{}
	for _, t := range taken {
		used[t] = true
	}
	for n := 2; ; n++ {
		if c := fmt.Sprintf("%s (%d)", title, n); !used[c] {
			if len(c) > 500 {
				return "", fmt.Errorf("%w: title too long", ErrInvalidArgument)
			}
			return c, nil
		}
	}
}

// checkLimits locks the tenant row (serialising concurrent quota checks) and verifies that
// adding size bytes (replacing alreadyCounted bytes) stays within the limits.
func (s *Service) checkLimits(ctx context.Context, q *db.Queries, tenantID string, size, alreadyCounted int64) error {
	t, err := q.GetTenantForUpdate(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("load tenant: %w", notFound(err))
	}
	if size > t.MaxUploadBytes || size > s.globalMaxBytes {
		return ErrTooLarge
	}
	used, err := q.TenantStorageUsed(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("storage used: %w", err)
	}
	if used-alreadyCounted+size > t.StorageQuotaBytes || (size == 0 && used >= t.StorageQuotaBytes) {
		return ErrQuotaExceeded
	}
	return nil
}

// Get returns a tenant's live video.
func (s *Service) Get(ctx context.Context, tenantID, id string) (db.Video, error) {
	v, err := s.q.GetTenantVideo(ctx, db.GetTenantVideoParams{ID: id, TenantID: tenantID})
	return v, notFound(err)
}

// GetAny returns a video regardless of tenant (internal use: worker, embed page).
func (s *Service) GetAny(ctx context.Context, id string) (db.Video, error) {
	v, err := s.q.GetVideo(ctx, id)
	return v, notFound(err)
}

// List returns a page of a tenant's videos, newest first, and the cursor for the next page.
func (s *Service) List(ctx context.Context, tenantID, cursor string, limit int) ([]db.Video, string, error) {
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	p := db.ListTenantVideosParams{TenantID: tenantID, Lim: int32(limit) + 1} // #nosec G115 -- bounded above
	if cursor != "" {
		ts, id, err := decodeCursor(cursor)
		if err != nil {
			return nil, "", err
		}
		p.CursorCreatedAt, p.CursorID = &ts, &id
	}
	vs, err := s.q.ListTenantVideos(ctx, p)
	if err != nil {
		return nil, "", fmt.Errorf("list videos: %w", err)
	}
	next := ""
	if len(vs) > limit {
		vs = vs[:limit]
		last := vs[len(vs)-1]
		next = encodeCursor(last.CreatedAt, last.ID)
	}
	return vs, next, nil
}

func encodeCursor(t time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(t.UnixMicro(), 10) + "|" + id))
}

func decodeCursor(c string) (time.Time, string, error) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, "", ErrInvalidCursor
	}
	ts, id, ok := strings.Cut(string(b), "|")
	if !ok || len(id) != 36 {
		return time.Time{}, "", ErrInvalidCursor
	}
	us, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return time.Time{}, "", ErrInvalidCursor
	}
	return time.UnixMicro(us), id, nil
}

// BeginUpload validates an upload of size bytes for a tenant's video and moves it
// created → uploading.
func (s *Service) BeginUpload(ctx context.Context, tenantID, videoID string, size int64) (db.Video, error) {
	if size <= 0 {
		return db.Video{}, fmt.Errorf("%w: upload size must be known and positive", ErrInvalidArgument)
	}
	var out db.Video
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		v, err := q.GetVideoForUpdate(ctx, videoID)
		if err != nil {
			return notFound(err)
		}
		if v.TenantID != tenantID {
			return ErrNotFound
		}
		if v.DeletedAt != nil {
			return ErrDeleted
		}
		if Status(v.Status) != StatusCreated {
			return ErrUploadStarted
		}
		var counted int64
		if v.UploadSizeBytes != nil {
			counted = *v.UploadSizeBytes
		}
		if err := s.checkLimits(ctx, q, tenantID, size, counted); err != nil {
			return err
		}
		if err := q.SetVideoUploadSize(ctx, db.SetVideoUploadSizeParams{ID: videoID, UploadSizeBytes: &size}); err != nil {
			return fmt.Errorf("set upload size: %w", err)
		}
		out, err = s.transitionTx(ctx, tx, v, State{Status: StatusUploading}, nil)
		return err
	})
	return out, err
}

// CompleteUpload marks the upload finished (uploading → uploaded) and enqueues transcoding
// in the same transaction, so a finished upload can never be left without a job.
func (s *Service) CompleteUpload(ctx context.Context, videoID string, size int64) (db.Video, error) {
	return s.transition(ctx, videoID, State{Status: StatusUploaded}, nil, func(tx pgx.Tx, v db.Video) error {
		if err := s.q.WithTx(tx).SetVideoSourceSize(ctx, db.SetVideoSourceSizeParams{ID: v.ID, SourceSizeBytes: &size}); err != nil {
			return fmt.Errorf("set source size: %w", err)
		}
		if s.jobs != nil {
			if err := s.jobs.EnqueueTranscode(ctx, tx, v.ID); err != nil {
				return fmt.Errorf("enqueue transcode: %w", err)
			}
		}
		return nil
	})
}

// StartProcessing moves uploaded → processing. If the video is already processing or
// partially published (a retried job), it is returned unchanged so work can resume.
func (s *Service) StartProcessing(ctx context.Context, videoID string) (db.Video, error) {
	var out db.Video
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		v, err := s.q.WithTx(tx).GetVideoForUpdate(ctx, videoID)
		if err != nil {
			return notFound(err)
		}
		if v.DeletedAt != nil {
			return ErrDeleted
		}
		switch {
		case Status(v.Status) == StatusProcessing, Status(v.Status) == StatusReady && v.Partial:
			out = v
			return nil
		}
		out, err = s.transitionTx(ctx, tx, v, State{Status: StatusProcessing}, nil)
		return err
	})
	return out, err
}

// Publish makes the video playable: partial=true after the first rendition (fast publish),
// partial=false once every rendition is done.
func (s *Service) Publish(ctx context.Context, videoID string, partial bool) (db.Video, error) {
	return s.transition(ctx, videoID, State{Status: StatusReady, Partial: partial}, nil, nil)
}

// Fail marks the video failed with a human-readable reason.
func (s *Service) Fail(ctx context.Context, videoID, reason string) (db.Video, error) {
	if len(reason) > 1000 {
		reason = reason[:1000]
	}
	return s.transition(ctx, videoID, State{Status: StatusFailed}, &reason, nil)
}

// Delete soft-deletes a tenant's video, emits video.deleted and schedules media removal.
func (s *Service) Delete(ctx context.Context, tenantID, videoID string) error {
	return db.InTx(ctx, s.pool, func(tx pgx.Tx) error { return s.deleteTx(ctx, tx, tenantID, videoID) })
}

// CancelUpload deletes a video whose upload has not finished (created or uploading), e.g. when
// the uploader cancels it. The row is locked first, so an upload that completes at the same
// moment is never deleted by a cancel: that returns ErrUploadFinished.
func (s *Service) CancelUpload(ctx context.Context, tenantID, videoID string) error {
	return db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		v, err := s.q.WithTx(tx).GetVideoForUpdate(ctx, videoID)
		if err != nil {
			return notFound(err)
		}
		if v.TenantID != tenantID || v.DeletedAt != nil {
			return ErrNotFound
		}
		if st := Status(v.Status); st != StatusCreated && st != StatusUploading {
			return ErrUploadFinished
		}
		return s.deleteTx(ctx, tx, tenantID, videoID)
	})
}

func (s *Service) deleteTx(ctx context.Context, tx pgx.Tx, tenantID, videoID string) error {
	v, err := s.q.WithTx(tx).SoftDeleteVideo(ctx, db.SoftDeleteVideoParams{ID: videoID, TenantID: tenantID})
	if err != nil {
		return notFound(err)
	}
	if s.events != nil {
		if err := s.events.Publish(ctx, tx, v.TenantID, Event{Type: EventDeleted, Video: v}); err != nil {
			return fmt.Errorf("publish event: %w", err)
		}
	}
	if s.jobs != nil {
		if err := s.jobs.EnqueuePurge(ctx, tx, v.ID); err != nil {
			return fmt.Errorf("enqueue purge: %w", err)
		}
	}
	return nil
}

// SetSourceInfo records probe results for the source file.
func (s *Service) SetSourceInfo(ctx context.Context, videoID string, duration float64, width, height int32, meta json.RawMessage) error {
	return s.q.SetVideoSourceInfo(ctx, db.SetVideoSourceInfoParams{
		ID: videoID, DurationSeconds: &duration, Width: &width, Height: &height, SourceMetadata: meta,
	})
}

// SetAudioLayout records how a video's audio is packaged ("muxed" or "demuxed").
func (s *Service) SetAudioLayout(ctx context.Context, videoID, layout string) error {
	return s.q.SetVideoAudioLayout(ctx, db.SetVideoAudioLayoutParams{ID: videoID, AudioLayout: layout})
}

// SetPoster records that a poster image exists.
func (s *Service) SetPoster(ctx context.Context, videoID string) error {
	return db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.SetVideoPoster(ctx, videoID); err != nil {
			return fmt.Errorf("set poster flag: %w", err)
		}
		// Phase 14: the worker's poster is also the first row of the video's poster list.
		if err := q.InsertAutoPoster(ctx, videoID); err != nil {
			return fmt.Errorf("record auto poster: %w", err)
		}
		return nil
	})
}

// UpsertRendition creates or resets a rendition row.
func (s *Service) UpsertRendition(ctx context.Context, p db.UpsertRenditionParams) (db.Rendition, error) {
	return s.q.UpsertRendition(ctx, p)
}

// SetRenditionStatus updates a rendition's status.
func (s *Service) SetRenditionStatus(ctx context.Context, p db.SetRenditionStatusParams) error {
	return s.q.SetRenditionStatus(ctx, p)
}

// Renditions lists a video's renditions, lowest first.
func (s *Service) Renditions(ctx context.Context, videoID string) ([]db.Rendition, error) {
	return s.q.ListRenditions(ctx, videoID)
}

func (s *Service) transition(ctx context.Context, videoID string, to State, reason *string, after func(pgx.Tx, db.Video) error) (db.Video, error) {
	var out db.Video
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		v, err := s.q.WithTx(tx).GetVideoForUpdate(ctx, videoID)
		if err != nil {
			return notFound(err)
		}
		if v.DeletedAt != nil {
			return ErrDeleted
		}
		out, err = s.transitionTx(ctx, tx, v, to, reason)
		if err != nil {
			return err
		}
		if after != nil {
			return after(tx, out)
		}
		return nil
	})
	return out, err
}

// transitionTx validates and applies a transition on a row already locked by tx, and
// publishes the matching webhook event in the same transaction.
func (s *Service) transitionTx(ctx context.Context, tx pgx.Tx, v db.Video, to State, reason *string) (db.Video, error) {
	from := State{Status: Status(v.Status), Partial: v.Partial}
	if err := CheckTransition(from, to); err != nil {
		return db.Video{}, err
	}
	nv, err := s.q.WithTx(tx).UpdateVideoStatus(ctx, db.UpdateVideoStatusParams{
		ID: v.ID, Status: string(to.Status), Partial: to.Partial, FailureReason: reason,
	})
	if err != nil {
		return db.Video{}, fmt.Errorf("update status: %w", err)
	}
	evType := ""
	switch {
	case to.Status == StatusReady && to.Partial:
		evType = EventPartialReady
	case to.Status == StatusReady:
		evType = EventReady
	case to.Status == StatusFailed:
		evType = EventFailed
	}
	if evType != "" && s.events != nil {
		if err := s.events.Publish(ctx, tx, nv.TenantID, Event{Type: evType, Video: nv}); err != nil {
			return db.Video{}, fmt.Errorf("publish event: %w", err)
		}
	}
	// fully ready: the hover-preview frames are made from the finished renditions
	if to.Status == StatusReady && !to.Partial && s.jobs != nil {
		if err := s.jobs.EnqueueSprites(ctx, tx, nv.ID, nv.Version); err != nil {
			return db.Video{}, err
		}
	}
	if s.events != nil {
		if err := s.events.Publish(ctx, tx, nv.TenantID, Event{Type: EventStatusChanged, Video: nv,
			Data: map[string]any{"previous": from}}); err != nil {
			return db.Video{}, fmt.Errorf("publish status change: %w", err)
		}
	}
	return nv, nil
}

// Move puts a video into folderID (nil = tenant root). The folder must belong to the tenant.
func (s *Service) Move(ctx context.Context, tenantID, videoID string, folderID *string) (db.Video, error) {
	v, err := s.q.MoveVideo(ctx, db.MoveVideoParams{ID: videoID, TenantID: tenantID, FolderID: folderID})
	if isFKViolation(err) {
		return db.Video{}, fmt.Errorf("%w: folder not found", ErrInvalidArgument)
	}
	if err != nil {
		return db.Video{}, notFound(err)
	}
	return v, nil
}

// DetailsPatch changes descriptive fields; nil fields are kept.
type DetailsPatch struct {
	Title          *string
	Description    *string
	Subtitle       *string
	Tags           []string // nil = keep
	SetPrivacy     bool     // apply PrivacyType (nil = inherit from the project)
	PrivacyType    *string
	PrivacyDomains []string // nil = keep
}

// UpdateDetails applies p to a tenant's video.
func (s *Service) UpdateDetails(ctx context.Context, tenantID, videoID string, p DetailsPatch) (db.Video, error) {
	if p.Title != nil && (len(*p.Title) > 500 || strings.TrimSpace(*p.Title) == "") {
		return db.Video{}, fmt.Errorf("%w: title must be 1-500 characters", ErrInvalidArgument)
	}
	if p.Subtitle != nil && len(*p.Subtitle) > 500 {
		return db.Video{}, fmt.Errorf("%w: subtitle is longer than 500 characters", ErrInvalidArgument)
	}
	if p.Description != nil && len(*p.Description) > 10000 {
		return db.Video{}, fmt.Errorf("%w: description is longer than 10000 characters", ErrInvalidArgument)
	}
	if len(p.Tags) > 100 {
		return db.Video{}, fmt.Errorf("%w: at most 100 tags", ErrInvalidArgument)
	}
	v, err := s.q.UpdateVideoDetails(ctx, db.UpdateVideoDetailsParams{
		ID: videoID, TenantID: tenantID, Title: p.Title, Description: p.Description, Subtitle: p.Subtitle, Tags: p.Tags,
		SetPrivacy: p.SetPrivacy, PrivacyType: p.PrivacyType, PrivacyDomains: p.PrivacyDomains,
	})
	if err != nil {
		return db.Video{}, notFound(err)
	}
	return v, nil
}

func isFKViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

// FinishRendition records a rendition's actual output.
func (s *Service) FinishRendition(ctx context.Context, p db.FinishRenditionParams) error {
	return s.q.FinishRendition(ctx, p)
}

// StuckUploads lists videos left in uploading since before olderThan.
func (s *Service) StuckUploads(ctx context.Context, olderThan time.Time) ([]db.Video, error) {
	return s.q.ListStuckUploads(ctx, olderThan)
}

// StaleUploads lists videos still created/uploading that were created before olderThan.
func (s *Service) StaleUploads(ctx context.Context, olderThan time.Time) ([]db.Video, error) {
	return s.q.ListStaleUploads(ctx, olderThan)
}

// Tenant returns a tenant row.
func (s *Service) Tenant(ctx context.Context, id string) (db.Tenant, error) {
	return s.q.GetTenant(ctx, id)
}

// FailedUnpurged lists failed videos (failed before olderThan) whose source is still stored.
func (s *Service) FailedUnpurged(ctx context.Context, olderThan time.Time) ([]db.Video, error) {
	return s.q.ListFailedUnpurged(ctx, olderThan)
}

// MarkSourcePurged records that a failed video's source upload was deleted.
func (s *Service) MarkSourcePurged(ctx context.Context, id string) error {
	return s.q.MarkSourcePurged(ctx, id)
}

// ErrSourceMissing means a failed video can't be retried because its source was purged.
var ErrSourceMissing = errors.New("source file no longer available")

// RetryTranscode re-queues transcoding (admin action). A failed video goes back to uploaded
// (its failure reason is cleared) if sourceExists; a video stuck in uploaded/processing just
// gets a new job (a duplicate of a running job is prevented by the queue's unique options).
func (s *Service) RetryTranscode(ctx context.Context, videoID string, sourceExists bool) (db.Video, error) {
	var out db.Video
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		v, err := s.q.WithTx(tx).GetVideoForUpdate(ctx, videoID)
		if err != nil {
			return notFound(err)
		}
		if v.DeletedAt != nil {
			return ErrDeleted
		}
		switch Status(v.Status) {
		case StatusFailed:
			if !sourceExists || v.SourcePurgedAt != nil {
				return ErrSourceMissing
			}
			if out, err = s.transitionTx(ctx, tx, v, State{Status: StatusUploaded}, nil); err != nil {
				return err
			}
		case StatusUploaded, StatusProcessing:
			out = v
		default:
			return fmt.Errorf("%w: cannot retry a %s video", ErrInvalidTransition, v.Status)
		}
		if s.jobs == nil {
			return errors.New("no job queue configured")
		}
		return s.jobs.EnqueueTranscode(ctx, tx, v.ID)
	})
	return out, err
}
