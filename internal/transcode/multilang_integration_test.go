package transcode_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"media-service/internal/db"
	"media-service/internal/queue"
	"media-service/internal/storage"
	"media-service/internal/tracks"
	"media-service/internal/transcode"
)

func (h *harness) readKey(t *testing.T, key string) string {
	t.Helper()
	rc, err := h.store.Open(context.Background(), key)
	if err != nil {
		t.Fatalf("open %s: %v", key, err)
	}
	defer func() { _ = rc.Close() }()
	b, _ := io.ReadAll(rc)
	return string(b)
}

func (h *harness) transcodeNow(t *testing.T, file string) db.Video {
	t.Helper()
	id := h.upload(t, file)
	w := h.worker(t, transcode.TimeoutPolicy{Min: time.Minute, Max: 5 * time.Minute, Factor: 3})
	if err := w.Work(context.Background(), job(id, 1, 5)); err != nil {
		t.Fatalf("transcode %s: %v", file, err)
	}
	v, err := h.videos.GetAny(context.Background(), id)
	if err != nil || v.Status != "ready" || v.Partial {
		t.Fatalf("%s: %+v %v", file, v, err)
	}
	return v
}

func (h *harness) transcodeJobs(t *testing.T, videoID string) int {
	t.Helper()
	var n int
	if err := h.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM river_job WHERE kind = 'transcode' AND args->>'video_id' = $1`, videoID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

var mediaLine = regexp.MustCompile(`(?m)^#EXT-X-MEDIA:TYPE=(AUDIO|SUBTITLES),.*$`)

// TestMultiLanguageSource: every audio stream of the source becomes one AAC rendition in the
// "aud" group, the video renditions carry no audio, text subtitle streams become subtitle
// tracks, and an extra audio language is added later without re-encoding the video.
func TestMultiLanguageSource(t *testing.T) {
	h := newHarness(t, 0)
	ctx := context.Background()
	v := h.transcodeNow(t, "sample_multilang.mp4")
	if v.AudioLayout != "demuxed" {
		t.Fatalf("layout %s", v.AudioLayout)
	}
	as, ss, err := h.tracks.List(ctx, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(as) != 2 || as[0].Language != "uz" || as[1].Language != "ru" || as[0].Label != "Oʻzbekcha" || as[1].Label != "Русский" ||
		!as[0].IsDefault || as[1].IsDefault || as[0].Status != "ready" || as[1].Status != "ready" || as[0].Dir == nil || *as[0].Dir == *as[1].Dir {
		t.Fatalf("audio tracks: %+v", as)
	}
	if len(ss) != 1 || ss[0].Language != "en" || ss[0].Source != "stream" || ss[0].Dir == nil || !strings.Contains(ss[0].Vtt, "Hello from the embedded track") {
		t.Fatalf("subtitle tracks: %+v", ss)
	}
	master := h.readKey(t, storage.MasterPlaylistKey(v.ID))
	media := mediaLine.FindAllString(master, -1)
	if len(media) != 3 ||
		!strings.Contains(master, `TYPE=AUDIO,GROUP-ID="aud",LANGUAGE="uz",NAME="Oʻzbekcha",DEFAULT=YES,AUTOSELECT=YES,CHANNELS="2",URI="audio/`+*as[0].Dir+`/index.m3u8"`) ||
		!strings.Contains(master, `LANGUAGE="ru",NAME="Русский",DEFAULT=NO`) ||
		!strings.Contains(master, `TYPE=SUBTITLES,GROUP-ID="subs",LANGUAGE="en",NAME="English",DEFAULT=NO,AUTOSELECT=YES,FORCED=NO,URI="subs/`+*ss[0].Dir+`/index.m3u8"`) ||
		!regexp.MustCompile(`CODECS="avc1\.[0-9a-f]{6},mp4a\.40\.2",AUDIO="aud",SUBTITLES="subs"\n360p/index\.m3u8`).MatchString(master) {
		t.Fatalf("master:\n%s", master)
	}
	// the video rendition has no audio track; each audio rendition is AAC and as long as the video
	if init := h.readKey(t, storage.RenditionKey(v.ID, "360p", "init.mp4")); strings.Contains(init, "mp4a") {
		t.Error("video rendition still contains audio")
	}
	for _, a := range as {
		if init := h.readKey(t, storage.AudioKey(v.ID, *a.Dir, "init.mp4")); !strings.Contains(init, "mp4a") || strings.Contains(init, "avcC") {
			t.Errorf("audio %s init segment", a.Language)
		}
		if a.DurationSeconds == nil || *a.DurationSeconds < 7.5 || *a.DurationSeconds > 8.5 {
			t.Errorf("audio %s duration %v", a.Language, a.DurationSeconds)
		}
	}
	seg0 := h.readKey(t, storage.SubtitleKey(v.ID, *ss[0].Dir, "seg_00000.vtt"))
	if !strings.HasPrefix(seg0, "WEBVTT\n\n") || !strings.Contains(seg0, "00:00:00.500 --> 00:00:03.000\nHello from the embedded track") {
		t.Errorf("subtitle segment:\n%s", seg0)
	}
	jobsBefore := h.transcodeJobs(t, v.ID)

	// ---- an extra language, uploaded later --------------------------------------------
	aw := &transcode.AudioTrackWorker{Pool: h.pool, Videos: h.videos, Tracks: h.tracks, Store: h.store, Tools: h.tools,
		WorkDir: t.TempDir(), Timeouts: transcode.TimeoutPolicy{Min: time.Minute, Max: 5 * time.Minute, Factor: 3}, Log: h.log}
	addAudio := func(language, file string) db.AudioTrack {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("..", "..", "testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		tr, err := h.tracks.CreateAudioUpload(ctx, v, tracks.AudioInput{Language: language, SizeBytes: int64(len(b))})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.tracks.BeginAudioUpload(ctx, v.TenantID, tr.ID, int64(len(b))); err != nil {
			t.Fatal(err)
		}
		if err := h.store.Put(ctx, storage.UploadKey(tr.ID), strings.NewReader(string(b))); err != nil {
			t.Fatal(err)
		}
		if err := h.tracks.CompleteAudioUpload(ctx, tr.ID); err != nil {
			t.Fatal(err)
		}
		if err := aw.Work(ctx, &river.Job[queue.AudioTrackArgs]{JobRow: &rivertype.JobRow{ID: 2, Kind: "audio_track", Attempt: 1, MaxAttempts: 5},
			Args: queue.AudioTrackArgs{TrackID: tr.ID}}); err != nil {
			t.Fatal(err)
		}
		got, err := h.tracks.Audio(ctx, v, tr.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	kk := addAudio("kk", "audio_8s.m4a") // 8.3 s against an 8 s video: within ±1 s
	if kk.Status != "ready" || kk.Label != "Қазақша" || kk.Dir == nil || kk.IsDefault {
		t.Fatalf("kk track: %+v", kk)
	}
	if ok, _ := h.store.Exists(ctx, storage.UploadKey(kk.ID)); ok {
		t.Error("uploaded audio file kept after encoding")
	}
	master = h.readKey(t, storage.MasterPlaylistKey(v.ID))
	if !strings.Contains(master, `LANGUAGE="kk",NAME="Қазақша",DEFAULT=NO,AUTOSELECT=YES,CHANNELS="2",URI="audio/`+*kk.Dir+`/index.m3u8"`) {
		t.Fatalf("master without the new language:\n%s", master)
	}
	long := addAudio("tr", "audio_12s.m4a")
	if long.Status != "failed" || long.Error == nil || !strings.Contains(*long.Error, "at most 1 second") || long.Dir != nil {
		t.Fatalf("12 s audio on an 8 s video: %+v %v", long, deref(long.Error))
	}
	if strings.Contains(h.readKey(t, storage.MasterPlaylistKey(v.ID)), `LANGUAGE="tr"`) {
		t.Error("rejected track published")
	}
	if n := h.transcodeJobs(t, v.ID); n != jobsBefore {
		t.Errorf("adding audio created %d transcode job(s)", n-jobsBefore)
	}
	evs := strings.Join(h.ev.of(v.ID), ",")
	if strings.Count(evs, "video.tracks_updated") != 2 { // kk ready, tr failed
		t.Errorf("events: %s", evs)
	}
}

// TestSubtitleStreamsInSource: SRT and ASS streams in a Matroska source become sanitised
// subtitle tracks; Uzbek characters survive.
func TestSubtitleStreamsInSource(t *testing.T) {
	h := newHarness(t, 0)
	ctx := context.Background()
	v := h.transcodeNow(t, "sample_subs.mkv")
	as, ss, err := h.tracks.List(ctx, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(as) != 1 || as[0].Language != "en" || !as[0].IsDefault {
		t.Fatalf("audio: %+v", as)
	}
	if len(ss) != 2 || ss[0].Language != "uz" || ss[1].Language != "ru" {
		t.Fatalf("subtitles: %+v", ss)
	}
	if !strings.Contains(ss[0].Vtt, "Oʻzbekcha") || !strings.Contains(ss[0].Vtt, "gʻalaba va maʼlumot") || strings.Contains(strings.ToLower(ss[0].Vtt), "<script") {
		t.Errorf("uz track:\n%s", ss[0].Vtt)
	}
	if !strings.Contains(ss[1].Vtt, "Русский текст") {
		t.Errorf("ru (ASS) track:\n%s", ss[1].Vtt)
	}
	if ig := tracks.Ignored(v); len(ig) != 0 {
		t.Errorf("ignored: %+v", ig)
	}
}
