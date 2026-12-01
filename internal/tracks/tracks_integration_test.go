package tracks_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"media-service/internal/db"
	"media-service/internal/dbtest"
	"media-service/internal/storage"
	"media-service/internal/tracks"
	"media-service/internal/video"
)

type events struct {
	mu  sync.Mutex
	got []video.Event
}

func (e *events) Publish(_ context.Context, _ pgx.Tx, _ string, ev video.Event) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.got = append(e.got, ev)
	return nil
}

func (e *events) count(typ string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, ev := range e.got {
		if ev.Type == typ {
			n++
		}
	}
	return n
}

type env struct {
	t     *testing.T
	pool  *pgxpool.Pool
	store *storage.LocalFS
	svc   *tracks.Service
	ev    *events
	now   time.Time
	tn    db.Tenant
}

func newEnv(t *testing.T) *env {
	pool := dbtest.New(t)
	store, err := storage.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, pool: pool, store: store, ev: &events{}, now: time.Now()}
	e.svc = tracks.New(pool, store, e.ev, nil)
	e.svc.Now = func() time.Time { return e.now }
	e.tn, err = db.New(pool).CreateTenant(context.Background(), db.CreateTenantParams{Name: "t", AllowedDomains: []string{},
		MaxUploadBytes: 1 << 30, MaxDurationSeconds: 3600, StorageQuotaBytes: 1 << 40})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// readyVideo creates a ready video of 65 s with one 360p rendition (no audio tracks yet).
func (e *env) readyVideo(layout string) db.Video {
	e.t.Helper()
	ctx := context.Background()
	var id string
	err := e.pool.QueryRow(ctx, `INSERT INTO videos (tenant_id, title, status, duration_seconds, width, height, audio_layout, ready_at)
		VALUES ($1, 'v', 'ready', 65, 640, 360, $2, now()) RETURNING id`, e.tn.ID, layout).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	codecs := "avc1.4d401e"
	if layout == "muxed" {
		codecs += ",mp4a.40.2"
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO renditions (video_id, name, width, height, bitrate_bps, codecs, status)
		VALUES ($1, '360p', 640, 360, 800000, $2, 'ready')`, id, codecs); err != nil {
		e.t.Fatal(err)
	}
	v, err := db.New(e.pool).GetVideo(ctx, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return v
}

func (e *env) read(key string) string {
	e.t.Helper()
	rc, err := e.store.Open(context.Background(), key)
	if err != nil {
		e.t.Fatalf("open %s: %v", key, err)
	}
	defer func() { _ = rc.Close() }()
	b, _ := io.ReadAll(rc)
	return string(b)
}

func (e *env) master(id string) string { return e.read(storage.MasterPlaylistKey(id)) }

const uzSRT = "1\n00:00:01,000 --> 00:00:03,000\nOʻzbekiston <script>alert(1)</script><b>gʻalaba</b>\n\n2\n00:00:31,000 --> 00:00:33,000\nmaʼlumot\n"

// cp1251 bytes of "1\n00:00:02,000 --> 00:00:04,000\nПривет\n"
var ruSRT1251 = append([]byte("1\n00:00:02,000 --> 00:00:04,000\n"), 0xCF, 0xF0, 0xE8, 0xE2, 0xE5, 0xF2, '\n')

func TestSubtitleLifecycle(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	v := e.readyVideo("demuxed")

	uz, err := e.svc.AddSubtitle(ctx, v, tracks.SubtitleInput{Language: "uz", Data: []byte(uzSRT)})
	if err != nil {
		t.Fatal(err)
	}
	if uz.Label != "Oʻzbekcha" || uz.Dir == nil || uz.CueCount != 2 || uz.OriginalEncoding != "utf-8" || strings.Contains(uz.Vtt, "script") {
		t.Fatalf("uz: %+v", uz)
	}
	if seg := e.read(storage.SubtitleKey(v.ID, *uz.Dir, "seg_00000.vtt")); !strings.Contains(seg, "00:00:01.000 --> 00:00:03.000\nOʻzbekiston <b>gʻalaba</b>") {
		t.Errorf("segment 0:\n%s", seg)
	}
	if pl := e.read(storage.SubtitleKey(v.ID, *uz.Dir, "index.m3u8")); strings.Count(pl, ".vtt") != 3 { // 65 s / 30 s
		t.Errorf("playlist:\n%s", pl)
	}
	ru, err := e.svc.AddSubtitle(ctx, v, tracks.SubtitleInput{Language: "rus", Default: true, Data: ruSRT1251})
	if err != nil {
		t.Fatal(err)
	}
	if ru.Language != "ru" || ru.Label != "Русский" || !ru.IsDefault || ru.OriginalEncoding != "windows-1251" || !strings.Contains(ru.Vtt, "Привет") {
		t.Fatalf("ru: %+v", ru)
	}
	ru2, err := e.svc.AddSubtitle(ctx, v, tracks.SubtitleInput{Language: "ru", Forced: true, Default: true, Data: ruSRT1251})
	if err != nil || ru2.Label != "Русский (forced)" || !ru2.IsDefault {
		t.Fatalf("ru2: %+v %v", ru2, err)
	}
	if got, _ := e.svc.Subtitle(ctx, v, ru.ID); got.IsDefault {
		t.Error("two default subtitle tracks")
	}
	m := e.master(v.ID)
	for _, want := range []string{
		`TYPE=SUBTITLES,GROUP-ID="subs",LANGUAGE="uz",NAME="Oʻzbekcha",DEFAULT=NO,AUTOSELECT=YES,FORCED=NO,URI="subs/` + *uz.Dir,
		`LANGUAGE="ru",NAME="Русский",DEFAULT=NO`,
		`LANGUAGE="ru",NAME="Русский (forced)",DEFAULT=YES,AUTOSELECT=YES,FORCED=YES`,
		`CODECS="avc1.4d401e",SUBTITLES="subs"` + "\n360p/index.m3u8",
	} {
		if !strings.Contains(m, want) {
			t.Errorf("master lacks %s:\n%s", want, m)
		}
	}

	// validation errors
	var ie *tracks.InputError
	if _, err := e.svc.AddSubtitle(ctx, v, tracks.SubtitleInput{Language: "ru", Label: "русский", Data: ruSRT1251}); !errors.As(err, &ie) || ie.Field != "label" {
		t.Errorf("duplicate label: %v", err)
	}
	if _, err := e.svc.AddSubtitle(ctx, v, tracks.SubtitleInput{Language: "en", Data: []byte("1\n00:00:01,000 --> 00:00:02,000\nok\n\n2\nbroken\n")}); !errors.As(err, &ie) || ie.Line != 6 {
		t.Errorf("parse error: %v", err)
	}
	if _, err := e.svc.AddSubtitle(ctx, v, tracks.SubtitleInput{Language: "xx", Data: []byte(uzSRT)}); !errors.As(err, &ie) || ie.Field != "language" {
		t.Errorf("language: %v", err)
	}
	if _, err := e.svc.AddSubtitle(ctx, v, tracks.SubtitleInput{Language: "en", OffsetMs: 600001, Data: []byte(uzSRT)}); !errors.As(err, &ie) {
		t.Errorf("offset: %v", err)
	}

	// offset: new directory, shifted cues, old directory kept until the grace period ends
	oldDir := *uz.Dir
	off := 1500
	uz, err = e.svc.UpdateSubtitle(ctx, v, uz.ID, tracks.SubtitlePatch{OffsetMs: &off})
	if err != nil || uz.Dir == nil || *uz.Dir == oldDir || uz.OffsetMs != 1500 {
		t.Fatalf("offset: %+v %v", uz, err)
	}
	if seg := e.read(storage.SubtitleKey(v.ID, *uz.Dir, "seg_00000.vtt")); !strings.Contains(seg, "00:00:02.500 --> 00:00:04.500") {
		t.Errorf("shifted segment:\n%s", seg)
	}
	if !strings.Contains(uz.Vtt, "00:00:01.000 --> 00:00:03.000") {
		t.Error("the stored file must keep the original times")
	}
	// rename and forced only touch the master playlist
	name, forced, def := "Oʻzbek tili", true, true
	dirBefore := *uz.Dir
	if uz, err = e.svc.UpdateSubtitle(ctx, v, uz.ID, tracks.SubtitlePatch{Label: &name, Forced: &forced, Default: &def}); err != nil || *uz.Dir != dirBefore || !uz.IsDefault {
		t.Fatalf("rename: %+v %v", uz, err)
	}
	if m := e.master(v.ID); !strings.Contains(m, `NAME="Oʻzbek tili",DEFAULT=YES,AUTOSELECT=YES,FORCED=YES`) || strings.Count(m, "DEFAULT=YES") != 1 {
		t.Errorf("master after rename:\n%s", m)
	}
	// replace: new content, offset kept
	if uz, err = e.svc.ReplaceSubtitle(ctx, v, uz.ID, []byte("WEBVTT\n\n00:10.000 --> 00:12.000\n<i>yangi</i>\n")); err != nil || *uz.Dir == dirBefore {
		t.Fatalf("replace: %+v %v", uz, err)
	}
	if seg := e.read(storage.SubtitleKey(v.ID, *uz.Dir, "seg_00000.vtt")); !strings.Contains(seg, "00:00:11.500 --> 00:00:13.500\n<i>yangi</i>") {
		t.Errorf("replaced segment:\n%s", seg)
	}
	// delete
	if err := e.svc.DeleteSubtitle(ctx, v, ru.ID); err != nil {
		t.Fatal(err)
	}
	if m := e.master(v.ID); strings.Contains(m, `NAME="Русский",`) {
		t.Errorf("deleted track still listed:\n%s", m)
	}
	if err := e.svc.DeleteSubtitle(ctx, v, ru.ID); !errors.Is(err, tracks.ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
	// garbage: nothing before the grace period, then the replaced/deleted directories go
	if n, _ := e.svc.CollectGarbage(ctx, 100); n != 0 {
		t.Errorf("collected %d before the grace period", n)
	}
	e.now = e.now.Add(2 * time.Hour)
	if n, err := e.svc.CollectGarbage(ctx, 100); err != nil || n != 3 { // uz before the offset, uz before the replace, deleted ru
		t.Errorf("collected %d %v", n, err)
	}
	if ok, _ := e.store.Exists(ctx, storage.SubtitleKey(v.ID, oldDir, "index.m3u8")); ok {
		t.Error("old directory still on disk")
	}
	if ok, _ := e.store.Exists(ctx, storage.SubtitleKey(v.ID, *uz.Dir, "index.m3u8")); !ok {
		t.Error("current directory deleted")
	}
	// every change published video.tracks_updated with the track lists
	if n := e.ev.count(video.EventTracksUpdated); n != 7 { // 3 adds, offset, rename, replace, delete
		t.Errorf("%d tracks_updated events", n)
	}
	e.ev.mu.Lock()
	last := e.ev.got[len(e.ev.got)-1]
	e.ev.mu.Unlock()
	if p, ok := last.Data["tracks"].(map[string]any); !ok || len(p["subtitles"].([]tracks.SubtitleView)) != 2 {
		t.Errorf("event payload: %+v", last.Data)
	}

	// another video's track is not reachable through this video
	other := e.readyVideo("demuxed")
	if _, err := e.svc.UpdateSubtitle(ctx, other, uz.ID, tracks.SubtitlePatch{Label: &name}); !errors.Is(err, tracks.ErrNotFound) {
		t.Errorf("foreign track: %v", err)
	}
	if _, err := e.svc.Subtitle(ctx, other, uz.ID); !errors.Is(err, tracks.ErrNotFound) {
		t.Errorf("foreign track read: %v", err)
	}
}

func TestSubtitleBeforeTranscode(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var id string
	if err := e.pool.QueryRow(ctx, `INSERT INTO videos (tenant_id, title, status) VALUES ($1, 'v', 'uploading') RETURNING id`, e.tn.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	v, _ := db.New(e.pool).GetVideo(ctx, id)
	st, err := e.svc.AddSubtitle(ctx, v, tracks.SubtitleInput{Language: "uz", Data: []byte(uzSRT)})
	if err != nil || st.Dir != nil {
		t.Fatalf("%+v %v", st, err)
	}
	if ok, _ := e.store.Exists(ctx, storage.MasterPlaylistKey(id)); ok {
		t.Error("master written for a video without renditions")
	}
	// the worker probes the source, then publishes pending subtitles
	if _, err := e.pool.Exec(ctx, `UPDATE videos SET duration_seconds = 20 WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.PublishPending(ctx, id); err != nil {
		t.Fatal(err)
	}
	if st, _ = e.svc.Subtitle(ctx, v, st.ID); st.Dir == nil {
		t.Fatal("not published after probing")
	}
	if pl := e.read(storage.SubtitleKey(id, *st.Dir, "index.m3u8")); !strings.Contains(pl, "#EXTINF:20.000,") {
		t.Errorf("playlist:\n%s", pl)
	}
}

func TestAudioOnLegacyAndDeletedVideos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	legacy := e.readyVideo("muxed")
	if _, err := e.svc.CreateAudioUpload(ctx, legacy, tracks.AudioInput{Language: "ru", SizeBytes: 100}); !errors.Is(err, tracks.ErrLegacyAudio) {
		t.Errorf("legacy video: %v", err)
	}
	// subtitles still work on a legacy video; its variants keep their muxed audio codecs
	if _, err := e.svc.AddSubtitle(ctx, legacy, tracks.SubtitleInput{Language: "ru", Data: ruSRT1251}); err != nil {
		t.Fatal(err)
	}
	if m := e.master(legacy.ID); !strings.Contains(m, `CODECS="avc1.4d401e,mp4a.40.2",SUBTITLES="subs"`) || strings.Contains(m, "AUDIO=") {
		t.Errorf("legacy master:\n%s", m)
	}
	v := e.readyVideo("demuxed")
	var ie *tracks.InputError
	if _, err := e.svc.CreateAudioUpload(ctx, v, tracks.AudioInput{Language: "und", SizeBytes: 100}); !errors.As(err, &ie) {
		t.Errorf("und language: %v", err)
	}
	if _, err := e.svc.CreateAudioUpload(ctx, v, tracks.AudioInput{Language: "ru", SizeBytes: 2 << 30}); !errors.Is(err, video.ErrTooLarge) {
		t.Errorf("too large: %v", err)
	}
	a, err := e.svc.CreateAudioUpload(ctx, v, tracks.AudioInput{Language: "ru", SizeBytes: 100})
	if err != nil || a.Status != "pending" || a.Label != "Русский" {
		t.Fatalf("%+v %v", a, err)
	}
	if _, err := e.svc.BeginAudioUpload(ctx, v.TenantID, a.ID, 99); !errors.As(err, &ie) {
		t.Errorf("wrong size: %v", err)
	}
	other, _ := db.New(e.pool).CreateTenant(ctx, db.CreateTenantParams{Name: "o", AllowedDomains: []string{}, MaxUploadBytes: 1, MaxDurationSeconds: 1, StorageQuotaBytes: 1})
	if _, err := e.svc.BeginAudioUpload(ctx, other.ID, a.ID, 100); !errors.Is(err, tracks.ErrNotFound) {
		t.Errorf("other tenant: %v", err)
	}
	if _, err := e.svc.BeginAudioUpload(ctx, v.TenantID, a.ID, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.BeginAudioUpload(ctx, v.TenantID, a.ID, 100); !errors.Is(err, tracks.ErrUploadState) {
		t.Errorf("second begin: %v", err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE videos SET deleted_at = now() WHERE id = $1`, v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddSubtitle(ctx, v, tracks.SubtitleInput{Language: "ru", Data: ruSRT1251}); !errors.Is(err, tracks.ErrVideoState) {
		t.Errorf("deleted video: %v", err)
	}
}
