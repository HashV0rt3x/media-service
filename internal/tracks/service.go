package tracks

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"media-service/internal/db"
	"media-service/internal/lang"
	"media-service/internal/storage"
	"media-service/internal/subtitle"
	"media-service/internal/video"
)

// Errors returned by the service.
var (
	ErrNotFound = errors.New("track not found")
	// ErrLegacyAudio: the video was transcoded before alternate audio existed (audio inside
	// every video rendition); extra audio languages need a one-time re-transcode.
	ErrLegacyAudio = errors.New("this video was processed before multi-language audio was available; re-transcode it once to add audio languages")
	ErrVideoState  = errors.New("the video is deleted or failed")
	ErrUploadState = errors.New("this audio track does not accept an upload now")
)

// InputError is a validation error shown to the user (field and, for subtitle files, line).
type InputError struct {
	Field string
	Line  int
	Msg   string
}

func (e *InputError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("%s: line %d: %s", e.Field, e.Line, e.Msg)
	}
	return e.Field + ": " + e.Msg
}

func inputErr(field, format string, a ...any) error {
	return &InputError{Field: field, Msg: fmt.Sprintf(format, a...)}
}

// Enqueuer schedules the encode of an uploaded audio file (inside the caller's transaction).
type Enqueuer interface {
	EnqueueAudioTrack(ctx context.Context, tx pgx.Tx, trackID string) error
	EnqueueSprites(ctx context.Context, tx pgx.Tx, videoID string, version int32) error
}

// Service manages tracks and writes master playlists.
type Service struct {
	pool   *pgxpool.Pool
	store  storage.Storage
	events video.Events
	jobs   Enqueuer
	// Now is the clock (tests); Grace is how long replaced track directories stay on disk.
	Now   func() time.Time
	Grace time.Duration
}

// New returns a Service. events and jobs may be nil (no webhooks / no audio uploads).
func New(pool *pgxpool.Pool, store storage.Storage, events video.Events, jobs Enqueuer) *Service {
	return &Service{pool: pool, store: store, events: events, jobs: jobs, Now: time.Now, Grace: time.Hour}
}

// ---- reading ---------------------------------------------------------------------------

// List returns the audio and subtitle tracks of a video.
func (s *Service) List(ctx context.Context, videoID string) ([]db.AudioTrack, []db.SubtitleTrack, error) {
	q := db.New(s.pool)
	a, err := q.ListAudioTracks(ctx, videoID)
	if err != nil {
		return nil, nil, fmt.Errorf("list audio tracks: %w", err)
	}
	st, err := q.ListSubtitleTracks(ctx, videoID)
	if err != nil {
		return nil, nil, fmt.Errorf("list subtitle tracks: %w", err)
	}
	return a, st, nil
}

// Audio returns one audio track of v (ErrNotFound if it belongs to another video).
func (s *Service) Audio(ctx context.Context, v db.Video, id string) (db.AudioTrack, error) {
	t, err := db.New(s.pool).GetAudioTrack(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (t.VideoID != v.ID || t.TenantID != v.TenantID)) {
		return db.AudioTrack{}, ErrNotFound
	}
	return t, err
}

// Subtitle returns one subtitle track of v (ErrNotFound if it belongs to another video).
func (s *Service) Subtitle(ctx context.Context, v db.Video, id string) (db.SubtitleTrack, error) {
	t, err := db.New(s.pool).GetSubtitleTrack(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (t.VideoID != v.ID || t.TenantID != v.TenantID)) {
		return db.SubtitleTrack{}, ErrNotFound
	}
	return t, err
}

// ---- validation ------------------------------------------------------------------------

// CleanLabel trims a track label and rejects empty, long or control/quote characters.
func CleanLabel(l string) (string, error) {
	l = strings.Join(strings.Fields(l), " ")
	if l == "" || len([]rune(l)) > 64 {
		return "", inputErr("label", "must be 1–64 characters")
	}
	for _, r := range l {
		if r == '"' || unicode.IsControl(r) {
			return "", inputErr("label", "must not contain quotes or control characters")
		}
	}
	return l, nil
}

// CleanLanguage normalises a language tag ("ru", "rus", "en-US") or "und".
func CleanLanguage(code string) (string, error) {
	code = strings.ToLower(strings.TrimSpace(code))
	if code == lang.Undetermined {
		return code, nil
	}
	if c, ok := lang.Normalize(code); ok {
		return c, nil
	}
	return "", inputErr("language", "unknown language code %q (use ISO 639-1, e.g. uz, ru, en)", code)
}

func defaultLabel(language, fallback string) string {
	if language != lang.Undetermined {
		return lang.Name(language)
	}
	return fallback
}

// uniqueLabel appends " 2", " 3"… to base until no other track uses it.
func uniqueLabel(base string, taken map[string]bool) string {
	l := base
	for n := 2; taken[strings.ToLower(l)]; n++ {
		suffix := " " + strconv.Itoa(n)
		r := []rune(base)
		if len(r)+len(suffix) > 64 {
			r = r[:64-len(suffix)]
		}
		l = string(r) + suffix
	}
	return l
}

// NewDir returns a fresh track directory name: prefix + 12 random base-36 characters.
func NewDir(prefix byte) string {
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"
	var b [12]byte
	_, _ = rand.Read(b[:])
	out := []byte{prefix}
	for _, c := range b {
		out = append(out, alphabet[int(c)%len(alphabet)])
	}
	return string(out)
}

// ---- transactions ----------------------------------------------------------------------

type txFn func(ctx context.Context, q *db.Queries, tx pgx.Tx) error

// mutate runs fn under the video's track lock, rewrites the master playlist and, when event
// is set, publishes video.tracks_updated — all before the commit.
func (s *Service) mutate(ctx context.Context, videoID string, event bool, fn txFn) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := db.New(tx)
	if _, err := q.LockVideoTracks(ctx, videoID); err != nil {
		return fmt.Errorf("lock tracks: %w", err)
	}
	if err := fn(ctx, q, tx); err != nil {
		return err
	}
	if err := s.writeMaster(ctx, q, videoID); err != nil {
		return err
	}
	if event && s.events != nil {
		v, err := q.GetVideo(ctx, videoID)
		if err != nil {
			return fmt.Errorf("load video: %w", err)
		}
		a, err := q.ListAudioTracks(ctx, videoID)
		if err != nil {
			return err
		}
		st, err := q.ListSubtitleTracks(ctx, videoID)
		if err != nil {
			return err
		}
		if err := s.events.Publish(ctx, tx, v.TenantID, video.Event{Type: video.EventTracksUpdated, Video: v,
			Data: map[string]any{"tracks": Payload(a, st)}}); err != nil {
			return fmt.Errorf("publish event: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func (s *Service) garbage(ctx context.Context, q *db.Queries, prefix string) error {
	return q.AddTrackGarbage(ctx, db.AddTrackGarbageParams{Prefix: prefix, DeleteAfter: s.Now().Add(s.Grace)})
}

// WriteMaster rewrites the master playlist of a video from its ready renditions and tracks.
func (s *Service) WriteMaster(ctx context.Context, videoID string) error {
	return s.mutate(ctx, videoID, false, func(context.Context, *db.Queries, pgx.Tx) error { return nil })
}

func (s *Service) writeMaster(ctx context.Context, q *db.Queries, videoID string) error {
	v, err := q.GetVideo(ctx, videoID)
	if err != nil {
		return fmt.Errorf("load video: %w", err)
	}
	if v.DeletedAt != nil {
		return nil
	}
	rs, err := q.ListRenditions(ctx, videoID)
	if err != nil {
		return fmt.Errorf("list renditions: %w", err)
	}
	var ready []db.Rendition
	for _, r := range rs {
		if r.Status == "ready" {
			ready = append(ready, r)
		}
	}
	if len(ready) == 0 {
		return nil // nothing playable yet; the worker writes the master with the first rendition
	}
	as, err := q.ListAudioTracks(ctx, videoID)
	if err != nil {
		return fmt.Errorf("list audio: %w", err)
	}
	ss, err := q.ListSubtitleTracks(ctx, videoID)
	if err != nil {
		return fmt.Errorf("list subtitles: %w", err)
	}
	var audio, subs []Media
	maxAudio, hasDefault := 0, false
	if v.AudioLayout == "demuxed" {
		for _, a := range as {
			if a.Status != "ready" || a.Dir == nil {
				continue
			}
			ch := 2
			if a.Channels != nil {
				ch = int(*a.Channels)
			}
			audio = append(audio, Media{Language: a.Language, Name: a.Label, Default: a.IsDefault, Channels: ch,
				URI: "audio/" + *a.Dir + "/" + MediaPlaylist})
			hasDefault = hasDefault || a.IsDefault
			if a.BitrateBps != nil {
				maxAudio = max(maxAudio, int(*a.BitrateBps))
			}
		}
		if len(audio) > 0 && !hasDefault {
			audio[0].Default = true
		}
	}
	for _, st := range ss {
		if st.Dir == nil {
			continue
		}
		subs = append(subs, Media{Language: st.Language, Name: st.Label, Default: st.IsDefault, Forced: st.IsForced,
			URI: "subs/" + *st.Dir + "/" + subtitle.Playlist})
	}
	vs := make([]Variant, 0, len(ready))
	for _, r := range ready {
		codecs := r.Codecs
		if len(audio) > 0 && !strings.Contains(codecs, "mp4a") {
			codecs += ",mp4a.40.2"
		}
		vs = append(vs, Variant{Dir: storage.RenditionDir(v.Version, r.Name), Width: int(r.Width), Height: int(r.Height), Bandwidth: int(r.BitrateBps) + maxAudio, Codecs: codecs})
	}
	if err := s.store.Put(ctx, storage.MasterPlaylistKey(videoID), strings.NewReader(string(Master(vs, audio, subs)))); err != nil {
		return fmt.Errorf("store master playlist: %w", err)
	}
	return nil
}

// CollectGarbage deletes replaced track directories whose grace period is over.
func (s *Service) CollectGarbage(ctx context.Context, limit int) (int, error) {
	q := db.New(s.pool)
	due, err := q.ListDueTrackGarbage(ctx, db.ListDueTrackGarbageParams{Now: s.Now(), Lim: int32(limit)}) // #nosec G115 -- small constant
	if err != nil {
		return 0, err
	}
	for _, p := range due {
		if err := s.store.DeletePrefix(ctx, p); err != nil {
			return 0, fmt.Errorf("delete %s: %w", p, err)
		}
		if err := q.DeleteTrackGarbage(ctx, p); err != nil {
			return 0, err
		}
	}
	return len(due), nil
}

// ---- subtitles -------------------------------------------------------------------------

// SubtitleInput describes a new subtitle track.
type SubtitleInput struct {
	Language string
	Label    string // empty: the language's own name
	Default  bool
	Forced   bool
	OffsetMs int
	Data     []byte // SRT or WebVTT in any supported encoding
}

func parseSubtitle(data []byte) (subtitle.Doc, error) {
	doc, err := subtitle.Parse(data)
	if err != nil {
		var pe *subtitle.ParseError
		if errors.As(err, &pe) {
			return doc, &InputError{Field: "file", Line: pe.Line, Msg: pe.Msg}
		}
		return doc, &InputError{Field: "file", Msg: err.Error()}
	}
	return doc, nil
}

func checkOffset(ms int) error {
	if time.Duration(abs(ms))*time.Millisecond > subtitle.MaxOffset {
		return inputErr("offset_ms", "must be between -%d and %d", subtitle.MaxOffset.Milliseconds(), subtitle.MaxOffset.Milliseconds())
	}
	return nil
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func liveVideo(ctx context.Context, q *db.Queries, id string) (db.Video, error) {
	v, err := q.GetVideo(ctx, id)
	if err != nil {
		return v, fmt.Errorf("load video: %w", err)
	}
	if v.DeletedAt != nil || v.Status == string(video.StatusFailed) {
		return v, ErrVideoState
	}
	return v, nil
}

// publishSubtitle writes the segments of t into a new directory when the video's duration is
// known and records it (the old directory goes to the garbage list).
func (s *Service) publishSubtitle(ctx context.Context, q *db.Queries, v db.Video, t db.SubtitleTrack) error {
	if v.DurationSeconds == nil || *v.DurationSeconds <= 0 {
		return nil
	}
	doc, err := subtitle.Parse([]byte(t.Vtt))
	if err != nil {
		return fmt.Errorf("stored subtitle %s: %w", t.ID, err)
	}
	cues := subtitle.Shift(doc.Cues, time.Duration(t.OffsetMs)*time.Millisecond)
	segs, pl := subtitle.Segments(cues, time.Duration(*v.DurationSeconds*float64(time.Second)))
	dir := NewDir('s')
	for _, sg := range segs { // segments first, playlist last
		if err := s.store.Put(ctx, storage.SubtitleKey(v.ID, dir, sg.Name), strings.NewReader(sg.Body)); err != nil {
			return fmt.Errorf("store subtitle segment: %w", err)
		}
	}
	// the whole track as one file (download link of the compatibility API, contract §8)
	if err := s.store.Put(ctx, storage.SubtitleKey(v.ID, dir, FullVTT), strings.NewReader(subtitle.WebVTT(cues))); err != nil {
		return fmt.Errorf("store full subtitle: %w", err)
	}
	if err := s.store.Put(ctx, storage.SubtitleKey(v.ID, dir, subtitle.Playlist), strings.NewReader(pl)); err != nil {
		return fmt.Errorf("store subtitle playlist: %w", err)
	}
	if t.Dir != nil {
		if err := s.garbage(ctx, q, storage.SubtitlePrefix(v.ID, *t.Dir)); err != nil {
			return err
		}
	}
	return q.SetSubtitleDir(ctx, db.SetSubtitleDirParams{ID: t.ID, Dir: &dir})
}

func takenSubtitleLabels(ctx context.Context, q *db.Queries, videoID, except string) (map[string]bool, error) {
	ts, err := q.ListSubtitleTracks(ctx, videoID)
	if err != nil {
		return nil, err
	}
	m := map[string]bool{}
	for _, t := range ts {
		if t.ID != except {
			m[strings.ToLower(t.Label)] = true
		}
	}
	return m, nil
}

// AddSubtitle validates, sanitises and stores a subtitle file and publishes it (when the
// video's duration is known; otherwise when the transcode has probed the source).
func (s *Service) AddSubtitle(ctx context.Context, v db.Video, in SubtitleInput) (db.SubtitleTrack, error) {
	language, err := CleanLanguage(in.Language)
	if err != nil {
		return db.SubtitleTrack{}, err
	}
	if err := checkOffset(in.OffsetMs); err != nil {
		return db.SubtitleTrack{}, err
	}
	label := ""
	if strings.TrimSpace(in.Label) != "" {
		if label, err = CleanLabel(in.Label); err != nil {
			return db.SubtitleTrack{}, err
		}
	}
	doc, err := parseSubtitle(in.Data)
	if err != nil {
		return db.SubtitleTrack{}, err
	}
	var out db.SubtitleTrack
	err = s.mutate(ctx, v.ID, true, func(ctx context.Context, q *db.Queries, _ pgx.Tx) error {
		cur, err := liveVideo(ctx, q, v.ID)
		if err != nil {
			return err
		}
		taken, err := takenSubtitleLabels(ctx, q, v.ID, "")
		if err != nil {
			return err
		}
		switch {
		case label == "":
			base := defaultLabel(language, "Subtitles")
			if in.Forced {
				base += " (forced)"
			}
			label = uniqueLabel(base, taken)
		case taken[strings.ToLower(label)]:
			return inputErr("label", "another subtitle track is already called %q", label)
		}
		if in.Default {
			if err := q.ClearDefaultSubtitleTrack(ctx, v.ID); err != nil {
				return err
			}
		}
		out, err = q.CreateSubtitleTrack(ctx, db.CreateSubtitleTrackParams{
			TenantID: v.TenantID, VideoID: v.ID, Language: language, Label: label, Source: "upload",
			IsDefault: in.Default, IsForced: in.Forced, OffsetMs: int32(in.OffsetMs), // #nosec G115 -- checked above
			Vtt: subtitle.WebVTT(doc.Cues), CueCount: int32(len(doc.Cues)), // #nosec G115 -- MaxCues
			OriginalFormat: doc.Format, OriginalEncoding: doc.Encoding,
		})
		if err != nil {
			return fmt.Errorf("create subtitle track: %w", err)
		}
		if err := s.publishSubtitle(ctx, q, cur, out); err != nil {
			return err
		}
		out, err = q.GetSubtitleTrack(ctx, out.ID)
		return err
	})
	return out, err
}

// SubtitlePatch changes a subtitle track's metadata; nil fields stay as they are.
type SubtitlePatch struct {
	Language *string
	Label    *string
	OffsetMs *int
	Default  *bool
	Forced   *bool
}

// UpdateSubtitle applies p. A new offset republishes the segments; everything else only
// changes the master playlist.
func (s *Service) UpdateSubtitle(ctx context.Context, v db.Video, id string, p SubtitlePatch) (db.SubtitleTrack, error) {
	var out db.SubtitleTrack
	err := s.mutate(ctx, v.ID, true, func(ctx context.Context, q *db.Queries, _ pgx.Tx) error {
		t, err := q.GetSubtitleTrack(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && t.VideoID != v.ID) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		cur, err := liveVideo(ctx, q, v.ID)
		if err != nil {
			return err
		}
		upd := db.UpdateSubtitleMetaParams{ID: t.ID, Language: t.Language, Label: t.Label, OffsetMs: t.OffsetMs, IsForced: t.IsForced}
		if p.Language != nil {
			if upd.Language, err = CleanLanguage(*p.Language); err != nil {
				return err
			}
		}
		if p.Label != nil {
			if upd.Label, err = CleanLabel(*p.Label); err != nil {
				return err
			}
			taken, err := takenSubtitleLabels(ctx, q, v.ID, t.ID)
			if err != nil {
				return err
			}
			if taken[strings.ToLower(upd.Label)] {
				return inputErr("label", "another subtitle track is already called %q", upd.Label)
			}
		}
		if p.OffsetMs != nil {
			if err := checkOffset(*p.OffsetMs); err != nil {
				return err
			}
			upd.OffsetMs = int32(*p.OffsetMs) // #nosec G115 -- checked
		}
		if p.Forced != nil {
			upd.IsForced = *p.Forced
		}
		if t, err = q.UpdateSubtitleMeta(ctx, upd); err != nil {
			return err
		}
		if p.Default != nil {
			if err := q.ClearDefaultSubtitleTrack(ctx, v.ID); err != nil {
				return err
			}
			if *p.Default {
				if err := q.SetDefaultSubtitleTrack(ctx, t.ID); err != nil {
					return err
				}
			}
		}
		if p.OffsetMs != nil {
			if err := s.publishSubtitle(ctx, q, cur, t); err != nil {
				return err
			}
		}
		out, err = q.GetSubtitleTrack(ctx, t.ID)
		return err
	})
	return out, err
}

// ReplaceSubtitle swaps the file of a track (metadata and offset stay).
func (s *Service) ReplaceSubtitle(ctx context.Context, v db.Video, id string, data []byte) (db.SubtitleTrack, error) {
	doc, err := parseSubtitle(data)
	if err != nil {
		return db.SubtitleTrack{}, err
	}
	var out db.SubtitleTrack
	err = s.mutate(ctx, v.ID, true, func(ctx context.Context, q *db.Queries, _ pgx.Tx) error {
		t, err := q.GetSubtitleTrack(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && t.VideoID != v.ID) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		cur, err := liveVideo(ctx, q, v.ID)
		if err != nil {
			return err
		}
		if t, err = q.ReplaceSubtitleContent(ctx, db.ReplaceSubtitleContentParams{ID: t.ID, Vtt: subtitle.WebVTT(doc.Cues),
			CueCount: int32(len(doc.Cues)), OriginalFormat: doc.Format, OriginalEncoding: doc.Encoding}); err != nil { // #nosec G115 -- MaxCues
			return err
		}
		if err := s.publishSubtitle(ctx, q, cur, t); err != nil {
			return err
		}
		out, err = q.GetSubtitleTrack(ctx, t.ID)
		return err
	})
	return out, err
}

// DeleteSubtitle removes a subtitle track (its files after the grace period).
func (s *Service) DeleteSubtitle(ctx context.Context, v db.Video, id string) error {
	return s.mutate(ctx, v.ID, true, func(ctx context.Context, q *db.Queries, _ pgx.Tx) error {
		t, err := q.GetSubtitleTrack(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && t.VideoID != v.ID) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if t.Dir != nil {
			if err := s.garbage(ctx, q, storage.SubtitlePrefix(v.ID, *t.Dir)); err != nil {
				return err
			}
		}
		return q.DeleteSubtitleTrack(ctx, t.ID)
	})
}

// AddStreamSubtitle stores a text subtitle stream extracted from the source (worker; no
// event — the video's own ready event follows). An existing track of the same stream is kept.
func (s *Service) AddStreamSubtitle(ctx context.Context, v db.Video, index int, language string, forced bool, data []byte) error {
	doc, err := parseSubtitle(data)
	if err != nil {
		return err
	}
	if language == "" {
		language = lang.Undetermined
	}
	return s.mutate(ctx, v.ID, false, func(ctx context.Context, q *db.Queries, _ pgx.Tx) error {
		ts, err := q.ListSubtitleTracks(ctx, v.ID)
		if err != nil {
			return err
		}
		taken := map[string]bool{}
		for _, t := range ts {
			if t.StreamIndex != nil && int(*t.StreamIndex) == index {
				return nil
			}
			taken[strings.ToLower(t.Label)] = true
		}
		base := defaultLabel(language, "Subtitles")
		if forced {
			base += " (forced)"
		}
		idx := int32(index) // #nosec G115 -- stream ordinal
		_, err = q.CreateSubtitleTrack(ctx, db.CreateSubtitleTrackParams{
			TenantID: v.TenantID, VideoID: v.ID, Language: language, Label: uniqueLabel(base, taken), Source: "stream",
			StreamIndex: &idx, IsForced: forced, Vtt: subtitle.WebVTT(doc.Cues), CueCount: int32(len(doc.Cues)), // #nosec G115
			OriginalFormat: doc.Format, OriginalEncoding: doc.Encoding,
		})
		return err
	})
}

// PublishPending publishes subtitle tracks that were added before the video's duration was
// known and rewrites the master playlist (worker, after probing).
func (s *Service) PublishPending(ctx context.Context, videoID string) error {
	return s.mutate(ctx, videoID, false, func(ctx context.Context, q *db.Queries, _ pgx.Tx) error {
		v, err := q.GetVideo(ctx, videoID)
		if err != nil {
			return err
		}
		ts, err := q.ListSubtitleTracks(ctx, videoID)
		if err != nil {
			return err
		}
		for _, t := range ts {
			if t.Dir == nil {
				if err := s.publishSubtitle(ctx, q, v, t); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// ---- audio -----------------------------------------------------------------------------

// AudioInput describes an extra audio language to be uploaded.
type AudioInput struct {
	Language  string
	Label     string
	SizeBytes int64
	Default   bool
}

func takenAudioLabels(ctx context.Context, q *db.Queries, videoID, except string) (map[string]bool, error) {
	ts, err := q.ListAudioTracks(ctx, videoID)
	if err != nil {
		return nil, err
	}
	m := map[string]bool{}
	for _, t := range ts {
		if t.ID != except {
			m[strings.ToLower(t.Label)] = true
		}
	}
	return m, nil
}

// CreateAudioUpload registers an extra audio track that waits for its file (tus upload).
func (s *Service) CreateAudioUpload(ctx context.Context, v db.Video, in AudioInput) (db.AudioTrack, error) {
	language, err := CleanLanguage(in.Language)
	if err != nil {
		return db.AudioTrack{}, err
	}
	if language == lang.Undetermined {
		return db.AudioTrack{}, inputErr("language", "choose the language of the new audio track")
	}
	label := ""
	if strings.TrimSpace(in.Label) != "" {
		if label, err = CleanLabel(in.Label); err != nil {
			return db.AudioTrack{}, err
		}
	}
	if in.SizeBytes <= 0 {
		return db.AudioTrack{}, inputErr("size_bytes", "must be positive")
	}
	var out db.AudioTrack
	err = s.mutate(ctx, v.ID, false, func(ctx context.Context, q *db.Queries, _ pgx.Tx) error {
		cur, err := liveVideo(ctx, q, v.ID)
		if err != nil {
			return err
		}
		if cur.AudioLayout != "demuxed" {
			return ErrLegacyAudio
		}
		tn, err := q.GetTenant(ctx, cur.TenantID)
		if err != nil {
			return err
		}
		if in.SizeBytes > tn.MaxUploadBytes {
			return fmt.Errorf("%w (limit %d bytes)", video.ErrTooLarge, tn.MaxUploadBytes)
		}
		taken, err := takenAudioLabels(ctx, q, v.ID, "")
		if err != nil {
			return err
		}
		switch {
		case label == "":
			label = uniqueLabel(defaultLabel(language, "Audio"), taken)
		case taken[strings.ToLower(label)]:
			return inputErr("label", "another audio track is already called %q", label)
		}
		size := in.SizeBytes
		out, err = q.CreateAudioTrack(ctx, db.CreateAudioTrackParams{TenantID: v.TenantID, VideoID: v.ID, Language: language,
			Label: label, Source: "upload", IsDefault: false, Status: "pending", UploadSizeBytes: &size})
		if err != nil {
			return fmt.Errorf("create audio track: %w", err)
		}
		if in.Default { // takes effect in the player once the track is ready
			if err := q.ClearDefaultAudioTrack(ctx, v.ID); err != nil {
				return err
			}
			if err := q.SetDefaultAudioTrack(ctx, out.ID); err != nil {
				return err
			}
			out.IsDefault = true
		}
		return nil
	})
	return out, err
}

// BeginAudioUpload is called when the tus upload of an audio track starts.
func (s *Service) BeginAudioUpload(ctx context.Context, tenantID, trackID string, size int64) (db.AudioTrack, error) {
	var out db.AudioTrack
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := db.New(tx)
	t, err := q.GetAudioTrackForUpdate(ctx, trackID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && t.TenantID != tenantID) {
		return out, ErrNotFound
	} else if err != nil {
		return out, err
	}
	if t.Source != "upload" || t.Status != "pending" {
		return out, ErrUploadState
	}
	if t.UploadSizeBytes == nil || *t.UploadSizeBytes != size {
		return out, inputErr("size", "Upload-Length must equal the size given when the track was created")
	}
	if _, err := liveVideo(ctx, q, t.VideoID); err != nil {
		return out, err
	}
	if err := q.SetAudioTrackStatus(ctx, db.SetAudioTrackStatusParams{ID: t.ID, Status: "uploading"}); err != nil {
		return out, err
	}
	t.Status = "uploading"
	return t, tx.Commit(ctx)
}

// CompleteAudioUpload queues the encode of a fully uploaded audio file.
func (s *Service) CompleteAudioUpload(ctx context.Context, trackID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := db.New(tx)
	t, err := q.GetAudioTrackForUpdate(ctx, trackID)
	if err != nil {
		return err
	}
	if t.Status != "uploading" {
		return ErrUploadState
	}
	if err := q.SetAudioTrackStatus(ctx, db.SetAudioTrackStatusParams{ID: t.ID, Status: "processing"}); err != nil {
		return err
	}
	if s.jobs != nil {
		if err := s.jobs.EnqueueAudioTrack(ctx, tx, t.ID); err != nil {
			return fmt.Errorf("enqueue audio track: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// AudioPatch changes an audio track's metadata; nil fields stay as they are.
type AudioPatch struct {
	Language *string
	Label    *string
	Default  *bool
}

// UpdateAudio applies p (master playlist only; no re-encode).
func (s *Service) UpdateAudio(ctx context.Context, v db.Video, id string, p AudioPatch) (db.AudioTrack, error) {
	var out db.AudioTrack
	err := s.mutate(ctx, v.ID, true, func(ctx context.Context, q *db.Queries, _ pgx.Tx) error {
		t, err := q.GetAudioTrack(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && t.VideoID != v.ID) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if _, err := liveVideo(ctx, q, v.ID); err != nil {
			return err
		}
		upd := db.UpdateAudioTrackMetaParams{ID: t.ID, Language: t.Language, Label: t.Label}
		if p.Language != nil {
			if upd.Language, err = CleanLanguage(*p.Language); err != nil {
				return err
			}
		}
		if p.Label != nil {
			if upd.Label, err = CleanLabel(*p.Label); err != nil {
				return err
			}
			taken, err := takenAudioLabels(ctx, q, v.ID, t.ID)
			if err != nil {
				return err
			}
			if taken[strings.ToLower(upd.Label)] {
				return inputErr("label", "another audio track is already called %q", upd.Label)
			}
		}
		if _, err := q.UpdateAudioTrackMeta(ctx, upd); err != nil {
			return err
		}
		if p.Default != nil && *p.Default {
			if err := q.ClearDefaultAudioTrack(ctx, v.ID); err != nil {
				return err
			}
			if err := q.SetDefaultAudioTrack(ctx, t.ID); err != nil {
				return err
			}
		}
		out, err = q.GetAudioTrack(ctx, t.ID)
		return err
	})
	return out, err
}

// DeleteAudio removes an audio track. If it was the default, the first remaining ready track
// becomes the default.
func (s *Service) DeleteAudio(ctx context.Context, v db.Video, id string) error {
	var uploadKey string
	err := s.mutate(ctx, v.ID, true, func(ctx context.Context, q *db.Queries, _ pgx.Tx) error {
		t, err := q.GetAudioTrack(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && t.VideoID != v.ID) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if t.Dir != nil {
			if err := s.garbage(ctx, q, storage.AudioPrefix(v.ID, *t.Dir)); err != nil {
				return err
			}
		}
		if err := q.DeleteAudioTrack(ctx, t.ID); err != nil {
			return err
		}
		if t.Source == "upload" {
			uploadKey = storage.UploadKey(t.ID)
		}
		if t.IsDefault {
			rest, err := q.ListAudioTracks(ctx, v.ID)
			if err != nil {
				return err
			}
			for _, r := range rest {
				if r.Status == "ready" {
					return q.SetDefaultAudioTrack(ctx, r.ID)
				}
			}
		}
		return nil
	})
	if err == nil && uploadKey != "" {
		_ = s.store.Delete(ctx, uploadKey)
		_ = s.store.Delete(ctx, uploadKey+".info")
	}
	return err
}

// StreamInfo is one audio stream of a source file (worker).
type StreamInfo struct {
	Index    int    // ordinal among the source's audio streams (ffmpeg 0:a:N)
	Language string // normalised ISO 639-1 or "und"
	Title    string
	Default  bool
}

// EnsureStreamAudio creates a track for every audio stream of the source that has none yet
// and returns all audio tracks of the video. The stream marked default (else the first)
// becomes the default unless the video already has one.
func (s *Service) EnsureStreamAudio(ctx context.Context, v db.Video, streams []StreamInfo) ([]db.AudioTrack, error) {
	var out []db.AudioTrack
	err := s.mutate(ctx, v.ID, false, func(ctx context.Context, q *db.Queries, _ pgx.Tx) error {
		ts, err := q.ListAudioTracks(ctx, v.ID)
		if err != nil {
			return err
		}
		have := map[int]bool{}
		taken := map[string]bool{}
		hasDefault := false
		for _, t := range ts {
			if t.StreamIndex != nil {
				have[int(*t.StreamIndex)] = true
			}
			taken[strings.ToLower(t.Label)] = true
			hasDefault = hasDefault || t.IsDefault
		}
		def := -1
		for _, st := range streams {
			if st.Default {
				def = st.Index
				break
			}
		}
		if def < 0 && len(streams) > 0 {
			def = streams[0].Index
		}
		for _, st := range streams {
			if have[st.Index] {
				continue
			}
			label := uniqueLabel(defaultLabel(st.Language, "Audio "+strconv.Itoa(st.Index+1)), taken)
			taken[strings.ToLower(label)] = true
			idx := int32(st.Index) // #nosec G115 -- stream ordinal
			if _, err := q.CreateAudioTrack(ctx, db.CreateAudioTrackParams{TenantID: v.TenantID, VideoID: v.ID,
				Language: st.Language, Label: label, Source: "stream", StreamIndex: &idx,
				IsDefault: !hasDefault && st.Index == def, Status: "pending"}); err != nil {
				return fmt.Errorf("create stream audio track: %w", err)
			}
		}
		out, err = q.ListAudioTracks(ctx, v.ID)
		return err
	})
	return out, err
}

// AudioResult describes an encoded audio rendition (worker).
type AudioResult struct {
	Dir             string
	Codecs          string
	BitrateBps      int
	Channels        int
	SizeBytes       int64
	DurationSeconds float64
}

// SetAudioStatus marks a track processing/failed (worker). event publishes tracks_updated.
func (s *Service) SetAudioStatus(ctx context.Context, videoID, trackID, status, msg string, event bool) error {
	return s.mutate(ctx, videoID, event, func(ctx context.Context, q *db.Queries, _ pgx.Tx) error {
		var e *string
		if msg != "" {
			e = &msg
		}
		return q.SetAudioTrackStatus(ctx, db.SetAudioTrackStatusParams{ID: trackID, Status: status, Error: e})
	})
}

// FinishAudio records an encoded audio rendition and publishes it in the master playlist.
func (s *Service) FinishAudio(ctx context.Context, videoID, trackID string, r AudioResult, event bool) error {
	return s.mutate(ctx, videoID, event, func(ctx context.Context, q *db.Queries, _ pgx.Tx) error {
		t, err := q.GetAudioTrackForUpdate(ctx, trackID)
		if err != nil {
			return err
		}
		if t.Dir != nil && *t.Dir != r.Dir {
			if err := s.garbage(ctx, q, storage.AudioPrefix(videoID, *t.Dir)); err != nil {
				return err
			}
		}
		br, ch := int32(r.BitrateBps), int32(r.Channels) // #nosec G115 -- small values
		if _, err := q.FinishAudioTrack(ctx, db.FinishAudioTrackParams{ID: t.ID, Dir: &r.Dir, Codecs: &r.Codecs, BitrateBps: &br,
			Channels: &ch, SizeBytes: &r.SizeBytes, DurationSeconds: &r.DurationSeconds}); err != nil {
			return err
		}
		ts, err := q.ListAudioTracks(ctx, videoID)
		if err != nil {
			return err
		}
		for _, x := range ts {
			if x.IsDefault {
				return nil
			}
		}
		return q.SetDefaultAudioTrack(ctx, t.ID)
	})
}

// ---- JSON views (API responses and webhooks) --------------------------------------------

// AudioView is the public representation of an audio track.
type AudioView struct {
	ID              string    `json:"id"`
	Language        string    `json:"language"`
	LanguageName    string    `json:"language_name"`
	Label           string    `json:"label"`
	Source          string    `json:"source"`
	Status          string    `json:"status"`
	Error           *string   `json:"error,omitempty"`
	Default         bool      `json:"default"`
	DurationSeconds *float64  `json:"duration_seconds,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
}

// SubtitleView is the public representation of a subtitle track.
type SubtitleView struct {
	ID           string    `json:"id"`
	Language     string    `json:"language"`
	LanguageName string    `json:"language_name"`
	Label        string    `json:"label"`
	Source       string    `json:"source"`
	Default      bool      `json:"default"`
	Forced       bool      `json:"forced"`
	OffsetMs     int32     `json:"offset_ms"`
	Cues         int32     `json:"cues"`
	Published    bool      `json:"published"`
	CreatedAt    time.Time `json:"created_at"`
}

// AudioJSON converts a track.
func AudioJSON(t db.AudioTrack) AudioView {
	return AudioView{ID: t.ID, Language: t.Language, LanguageName: lang.Name(t.Language), Label: t.Label, Source: t.Source,
		Status: t.Status, Error: t.Error, Default: t.IsDefault, DurationSeconds: t.DurationSeconds, CreatedAt: t.CreatedAt}
}

// SubtitleJSON converts a track.
func SubtitleJSON(t db.SubtitleTrack) SubtitleView {
	return SubtitleView{ID: t.ID, Language: t.Language, LanguageName: lang.Name(t.Language), Label: t.Label, Source: t.Source,
		Default: t.IsDefault, Forced: t.IsForced, OffsetMs: t.OffsetMs, Cues: t.CueCount, Published: t.Dir != nil, CreatedAt: t.CreatedAt}
}

// Payload is the "tracks" object of API responses and webhook events.
func Payload(as []db.AudioTrack, ss []db.SubtitleTrack) map[string]any {
	a := make([]AudioView, 0, len(as))
	for _, t := range as {
		a = append(a, AudioJSON(t))
	}
	st := make([]SubtitleView, 0, len(ss))
	for _, t := range ss {
		st = append(st, SubtitleJSON(t))
	}
	return map[string]any{"audio": a, "subtitles": st}
}

// IgnoredStream is a source stream that was not published (stored on the video).
type IgnoredStream struct {
	Kind     string `json:"kind"` // subtitle | audio
	Index    int    `json:"index"`
	Codec    string `json:"codec"`
	Language string `json:"language,omitempty"`
	Reason   string `json:"reason"`
}

// SetIgnored records the ignored streams of a video (worker).
func (s *Service) SetIgnored(ctx context.Context, videoID string, ig []IgnoredStream) error {
	if ig == nil {
		ig = []IgnoredStream{}
	}
	b, err := json.Marshal(ig)
	if err != nil {
		return err
	}
	return db.New(s.pool).SetVideoIgnoredStreams(ctx, db.SetVideoIgnoredStreamsParams{ID: videoID, IgnoredStreams: b})
}

// Ignored decodes a video's ignored streams.
func Ignored(v db.Video) []IgnoredStream {
	var ig []IgnoredStream
	_ = json.Unmarshal(v.IgnoredStreams, &ig)
	return ig
}

// FullVTT is the file name of a published subtitle track as one WebVTT document.
const FullVTT = "all.vtt"

// FullVTTKey returns the storage key of the complete WebVTT file of a published subtitle track,
// writing it first for tracks published before the file existed. ok is false while the track is
// not published yet (the video's duration is unknown).
func (s *Service) FullVTTKey(ctx context.Context, t db.SubtitleTrack) (key string, ok bool, err error) {
	if t.Dir == nil {
		return "", false, nil
	}
	key = storage.SubtitleKey(t.VideoID, *t.Dir, FullVTT)
	exists, err := s.store.Exists(ctx, key)
	if err != nil || exists {
		return key, err == nil, err
	}
	doc, err := subtitle.Parse([]byte(t.Vtt))
	if err != nil {
		return "", false, fmt.Errorf("stored subtitle %s: %w", t.ID, err)
	}
	cues := subtitle.Shift(doc.Cues, time.Duration(t.OffsetMs)*time.Millisecond)
	if err := s.store.Put(ctx, key, strings.NewReader(subtitle.WebVTT(cues))); err != nil {
		return "", false, fmt.Errorf("store full subtitle: %w", err)
	}
	return key, true, nil
}

// ReorderSubtitles sets the order of a video's subtitle tracks (player menu and master
// playlist). ids must list every subtitle track of the video exactly once.
func (s *Service) ReorderSubtitles(ctx context.Context, v db.Video, ids []string) ([]db.SubtitleTrack, error) {
	var out []db.SubtitleTrack
	err := s.mutate(ctx, v.ID, true, func(ctx context.Context, q *db.Queries, _ pgx.Tx) error {
		cur, err := q.ListSubtitleTracks(ctx, v.ID)
		if err != nil {
			return err
		}
		if len(ids) != len(cur) {
			return inputErr("subtitles", "pass every subtitle of the video exactly once")
		}
		seen := map[string]bool{}
		for i, id := range ids {
			if seen[id] {
				return inputErr("subtitles", "subtitle %s is listed twice", id)
			}
			seen[id] = true
			n, err := q.SetSubtitlePosition(ctx, db.SetSubtitlePositionParams{ID: id, VideoID: v.ID, Position: int32(i)}) // #nosec G115 -- bounded by len(cur)
			if err != nil {
				return err
			}
			if n == 0 {
				return ErrNotFound
			}
		}
		out, err = q.ListSubtitleTracks(ctx, v.ID)
		return err
	})
	return out, err
}

// ReplacedRendition is one finished rendition of a replacement version.
type ReplacedRendition struct {
	Name          string
	Width, Height int32
	BitrateBps    int32
	Codecs        string
	SizeBytes     int64
}

// ReplacedSource describes the probed replacement file.
type ReplacedSource struct {
	Duration      float64
	Width, Height int32
	Metadata      json.RawMessage
}

// FinishReplace switches a video to its replacement (compatibility API, contract §11.3) in one
// transaction under the track lock: the renditions of the new version replace the old rows, the
// old rendition directories and the old source's audio renditions go to the garbage list (players
// holding the old master keep working until the grace period ends), subtitles are re-cut to the
// new duration, the master playlist is rewritten, and a compat "done" status webhook is sent. The
// video's id, links, subtitles, uploaded posters and status (ready) do not change.
func (s *Service) FinishReplace(ctx context.Context, videoID string, version int32, rs []ReplacedRendition, src ReplacedSource) error {
	return s.mutate(ctx, videoID, false, func(ctx context.Context, q *db.Queries, tx pgx.Tx) error {
		v, err := q.GetVideoForUpdate(ctx, videoID)
		if err != nil {
			return fmt.Errorf("load video: %w", err)
		}
		if v.DeletedAt != nil {
			return video.ErrDeleted
		}
		repl, err := q.GetReplacement(ctx, videoID)
		if err != nil || repl.Version != version {
			return fmt.Errorf("replacement %d of %s is no longer pending", version, videoID)
		}
		old, err := q.ListRenditions(ctx, videoID)
		if err != nil {
			return err
		}
		for _, r := range old {
			if err := s.garbage(ctx, q, storage.VideoPrefix(videoID)+"/"+storage.RenditionDir(v.Version, r.Name)); err != nil {
				return err
			}
		}
		if err := q.DeleteRenditions(ctx, videoID); err != nil {
			return err
		}
		for _, r := range rs {
			size := r.SizeBytes
			if err := q.InsertReadyRendition(ctx, db.InsertReadyRenditionParams{VideoID: videoID, Name: r.Name, Width: r.Width,
				Height: r.Height, BitrateBps: r.BitrateBps, Codecs: r.Codecs, SizeBytes: &size}); err != nil {
				return fmt.Errorf("insert rendition: %w", err)
			}
		}
		dirs, err := q.DeleteStreamAudioTracks(ctx, videoID)
		if err != nil {
			return err
		}
		for _, d := range dirs {
			if d != nil {
				if err := s.garbage(ctx, q, storage.AudioPrefix(videoID, *d)); err != nil {
					return err
				}
			}
		}
		dur := src.Duration
		w, h := src.Width, src.Height
		nv, err := q.SwitchVideoVersion(ctx, db.SwitchVideoVersionParams{ID: videoID, Version: version, DurationSeconds: &dur,
			Width: &w, Height: &h, SourceMetadata: src.Metadata})
		if err != nil {
			return fmt.Errorf("switch version: %w", err)
		}
		if err := q.DeleteReplacement(ctx, videoID); err != nil {
			return err
		}
		// the frames of the old version go with its renditions; the new version gets its own
		if v.SpriteVersion != nil {
			if err := s.garbage(ctx, q, storage.SpritesPrefix(videoID, *v.SpriteVersion)); err != nil {
				return err
			}
		}
		if s.jobs != nil {
			if err := s.jobs.EnqueueSprites(ctx, tx, videoID, nv.Version); err != nil {
				return err
			}
		}
		subs, err := q.ListSubtitleTracks(ctx, videoID)
		if err != nil {
			return err
		}
		for _, st := range subs {
			if err := s.publishSubtitle(ctx, q, nv, st); err != nil {
				return err
			}
		}
		if s.events != nil {
			return s.events.Publish(ctx, tx, nv.TenantID, video.Event{Type: video.EventStatusChanged, Video: nv,
				Data: map[string]any{video.DataCompatStatus: "done"}})
		}
		return nil
	})
}

// AbortReplace ends a failed replacement: the video keeps playing its current version, the
// partial new version is discarded and a compat "error" status webhook carries the reason.
func (s *Service) AbortReplace(ctx context.Context, videoID string, version int32, reason string) error {
	return s.mutate(ctx, videoID, false, func(ctx context.Context, q *db.Queries, tx pgx.Tx) error {
		if err := q.DeleteReplacement(ctx, videoID); err != nil {
			return err
		}
		if err := s.garbage(ctx, q, storage.VersionPrefix(videoID, version)); err != nil {
			return err
		}
		v, err := q.GetVideo(ctx, videoID)
		if err != nil {
			return err
		}
		if s.events != nil {
			return s.events.Publish(ctx, tx, v.TenantID, video.Event{Type: video.EventStatusChanged, Video: v,
				Data: map[string]any{video.DataCompatStatus: "error", video.DataCompatMessage: reason}})
		}
		return nil
	})
}
