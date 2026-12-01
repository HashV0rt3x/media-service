package transcode

import (
	"context"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func testdata(name string) string { return filepath.Join("..", "..", "testdata", name) }

func tools(t *testing.T) *Tools {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	tl, err := NewTools(context.Background(), 2, "veryfast")
	if err != nil {
		t.Fatal(err)
	}
	return tl
}

func TestPlanLadder(t *testing.T) {
	tests := []struct {
		name string
		w, h int
		want []string // name:WxH
	}{
		{"1080p landscape", 1920, 1080, []string{"360p:640x360", "720p:1280x720", "1080p:1920x1080"}},
		{"720p landscape", 1280, 720, []string{"360p:640x360", "720p:1280x720"}},
		{"vertical 1080x1920", 1080, 1920, []string{"360p:360x640", "720p:720x1280", "1080p:1080x1920"}},
		{"small source never upscaled", 480, 270, []string{"360p:480x270"}},
		{"4k", 3840, 2160, []string{"360p:640x360", "720p:1280x720", "1080p:1920x1080"}},
		{"odd aspect", 1000, 750, []string{"360p:480x360", "720p:960x720"}},
		{"just below 720", 1278, 718, []string{"360p:640x360"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, p := range PlanLadder(tt.w, tt.h) {
				got = append(got, p.Name+":"+itoa(p.Width)+"x"+itoa(p.Height))
				if p.Width%2 != 0 || p.Height%2 != 0 {
					t.Fatalf("odd size %v", p)
				}
				if p.Width > max(tt.w, 2) || p.Height > max(tt.h, 2) {
					t.Fatalf("upscaled %v", p)
				}
			}
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Fatalf("got %v want %v", got, tt.want)
			}
		})
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestProbeAndValidate(t *testing.T) {
	tl := tools(t)
	tests := []struct {
		file      string
		wantErr   bool
		w, h      int
		hasAudio  bool
		maxDur    time.Duration
		errSubstr string
	}{
		{file: "sample_720p.mp4", w: 1280, h: 720, hasAudio: true, maxDur: time.Hour},
		{file: "sample_1080p.mp4", w: 1920, h: 1080, hasAudio: true, maxDur: time.Hour},
		{file: "sample_vertical.mp4", w: 1080, h: 1920, hasAudio: true, maxDur: time.Hour},
		{file: "sample_rotated_phone.mov", w: 720, h: 1280, hasAudio: true, maxDur: time.Hour},
		{file: "sample_small_noaudio.mp4", w: 480, h: 270, hasAudio: false, maxDur: time.Hour},
		{file: "sample_720p.mp4", wantErr: true, maxDur: 3 * time.Second, errSubstr: "exceeds the limit"},
		{file: "corrupt.mp4", wantErr: true, maxDur: time.Hour, errSubstr: "not a readable media file"},
		{file: "truncated.mp4", wantErr: true, maxDur: time.Hour, errSubstr: "not a readable media file"},
		{file: "malicious_playlist.mp4", wantErr: true, maxDur: time.Hour, errSubstr: "not a readable media file"},
	}
	for _, tt := range tests {
		t.Run(tt.file+"/"+tt.maxDur.String(), func(t *testing.T) {
			pr, err := tl.Probe(context.Background(), testdata(tt.file))
			if err == nil {
				err = Validate(pr, tt.maxDur)
			}
			if tt.wantErr {
				if err == nil || !IsInvalidInput(err) || !strings.Contains(err.Error(), tt.errSubstr) {
					t.Fatalf("want invalid input containing %q, got %v", tt.errSubstr, err)
				}
				if strings.Contains(err.Error(), "testdata") || strings.Contains(err.Error(), " @ 0x") {
					t.Fatalf("reason leaks internals: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if pr.Width != tt.w || pr.Height != tt.h || pr.HasAudio != tt.hasAudio || pr.Duration <= 0 {
				t.Fatalf("probe = %+v", pr)
			}
		})
	}
}

func TestValidatePolicy(t *testing.T) {
	ok := ProbeResult{FormatName: "mov,mp4,m4a,3gp,3g2,mj2", Duration: 10, Width: 1280, Height: 720, FrameRate: 30}
	tests := []struct {
		name   string
		mutate func(*ProbeResult)
		ok     bool
	}{
		{"ok", func(*ProbeResult) {}, true},
		{"hls container", func(p *ProbeResult) { p.FormatName = "hls" }, false},
		{"image2", func(p *ProbeResult) { p.FormatName = "image2" }, false},
		{"concat", func(p *ProbeResult) { p.FormatName = "concat" }, false},
		{"zero duration", func(p *ProbeResult) { p.Duration = 0 }, false},
		{"too wide", func(p *ProbeResult) { p.Width = 10000 }, false},
		{"tiny", func(p *ProbeResult) { p.Height = 8 }, false},
		{"silly fps", func(p *ProbeResult) { p.FrameRate = 1000 }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := ok
			tt.mutate(&p)
			if err := Validate(p, time.Hour); (err == nil) != tt.ok {
				t.Fatalf("Validate = %v, want ok=%v", err, tt.ok)
			}
		})
	}
}

func TestTranscodeArgsNoShell(t *testing.T) {
	tl := &Tools{Encoder: "libx264", Preset: "veryfast", Threads: 2}
	args := tl.TranscodeArgs("/data/uploads/x; rm -rf /", PlanLadder(1280, 720)[0], true, "/work/360p", nil)
	joined := strings.Join(args, " ")
	for _, want := range []string{"-protocol_whitelist file", "-format_whitelist", "file:/data/uploads/x; rm -rf /", "-hls_segment_type fmp4", "-hls_time 4", "-profile:v main", "scale=640:360"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args missing %q: %s", want, joined)
		}
	}
	// The hostile path stays a single argument.
	found := false
	for _, a := range args {
		if a == "file:/data/uploads/x; rm -rf /" {
			found = true
		}
	}
	if !found {
		t.Fatal("path was split")
	}
}

func TestParseMediaPlaylist(t *testing.T) {
	good := "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:4\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXTINF:4.000000,\nseg_00000.m4s\n#EXTINF:1.5,\nseg_00001.m4s\n#EXT-X-ENDLIST\n"
	segs, err := ParseMediaPlaylist([]byte(good))
	if err != nil || len(segs) != 2 || segs[1].Duration != 1.5 {
		t.Fatalf("%v %v", segs, err)
	}
	bad := []string{
		strings.Replace(good, "seg_00001.m4s", "../../etc/passwd", 1),
		strings.Replace(good, "seg_00001.m4s", "http://evil/x.m4s", 1),
		strings.Replace(good, "init.mp4", "../init.mp4", 1),
		strings.Replace(good, "#EXT-X-ENDLIST\n", "", 1),
	}
	for _, b := range bad {
		if _, err := ParseMediaPlaylist([]byte(b)); err == nil {
			t.Errorf("accepted bad playlist:\n%s", b)
		}
	}
}

func TestMasterPlaylist(t *testing.T) {
	got := string(MasterPlaylist([]Variant{
		{Name: "360p", Width: 640, Height: 360, Bandwidth: 900000, Codecs: "avc1.4d401f,mp4a.40.2"},
		{Name: "720p", Width: 1280, Height: 720, Bandwidth: 3000000, Codecs: "avc1.640028,mp4a.40.2"},
	}))
	want := "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-INDEPENDENT-SEGMENTS\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=900000,RESOLUTION=640x360,CODECS=\"avc1.4d401f,mp4a.40.2\"\n360p/index.m3u8\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=3000000,RESOLUTION=1280x720,CODECS=\"avc1.640028,mp4a.40.2\"\n720p/index.m3u8\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestTranscodeRendition(t *testing.T) {
	tl := tools(t)
	ctx := context.Background()
	src := testdata("sample_rotated_phone.mov")
	pr, err := tl.Probe(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	p := PlanLadder(pr.Width, pr.Height)[0]
	dir := t.TempDir()
	if err := tl.Transcode(ctx, src, p, pr.HasAudio, dir, nil); err != nil {
		t.Fatal(err)
	}
	st, err := InspectRendition(dir, pr.HasAudio)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(st.Codecs, "avc1.") || !strings.HasSuffix(st.Codecs, ",mp4a.40.2") || st.PeakBitrate <= 0 {
		t.Fatalf("stats %+v", st)
	}
	if st.Files[0] != InitSegment || st.Files[len(st.Files)-1] != MediaPlaylist {
		t.Fatalf("file order %v", st.Files)
	}
	// The hls demuxer is not whitelisted, so even our own playlist can't be probed as input.
	if _, err := tl.Probe(ctx, filepath.Join(dir, MediaPlaylist)); err == nil {
		t.Fatal("hls playlist accepted as input")
	}
	// Output is portrait 360x640 (rotation applied).
	args := []string{"-v", "error", "-select_streams", "v:0", "-show_entries", "stream=width,height", "-of", "csv=p=0", filepath.Join(dir, "seg_00000.m4s")}
	// Probe the first segment with its init segment concatenated.
	init, _ := os.ReadFile(filepath.Join(dir, InitSegment))
	seg, _ := os.ReadFile(filepath.Join(dir, "seg_00000.m4s"))
	joined := filepath.Join(dir, "joined.mp4")
	_ = os.WriteFile(joined, append(init, seg...), 0o600)
	args[len(args)-1] = joined
	res, err := exec.Command(tl.FFprobe, args...).Output()
	if err != nil || strings.TrimSpace(string(res)) != "360,640" {
		t.Fatalf("segment dims %q %v", res, err)
	}

	poster := filepath.Join(dir, "poster.jpg")
	if err := tl.Poster(ctx, src, 1, p.Width, p.Height, poster); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(poster); err != nil || fi.Size() == 0 {
		t.Fatalf("poster %v", err)
	}
}

func TestTimeoutPolicy(t *testing.T) {
	p := TimeoutPolicy{Min: 10 * time.Minute, Max: 6 * time.Hour, Factor: 3}
	tests := []struct {
		name       string
		dur        float64
		renditions int
		want       time.Duration
	}{
		{"tiny clip gets the minimum", 5, 1, 10*time.Minute + 15*time.Second},
		{"10 min lecture, 3 renditions", 600, 3, 10*time.Minute + 90*time.Minute},
		{"4 h lecture is capped", 4 * 3600, 3, 6 * time.Hour},
		{"zero renditions treated as one", 60, 0, 13 * time.Minute},
		{"negative duration", -5, 3, 10 * time.Minute},
		{"absurd duration", 1e300, 3, 6 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := p.For(tt.dur, tt.renditions); got != tt.want {
				t.Fatalf("For(%v,%d) = %v, want %v", tt.dur, tt.renditions, got, tt.want)
			}
		})
	}
}

// firstFrame decodes the first video frame of a rendition dir (init + first segment) to an image.
func firstFrame(t *testing.T, tl *Tools, dir string) image.Image {
	t.Helper()
	init, _ := os.ReadFile(filepath.Join(dir, InitSegment))
	seg, _ := os.ReadFile(filepath.Join(dir, "seg_00000.m4s"))
	joined := filepath.Join(dir, "joined.mp4")
	_ = os.WriteFile(joined, append(init, seg...), 0o600)
	out := filepath.Join(dir, "frame.png")
	if b, err := exec.Command(tl.FFmpeg, "-v", "error", "-y", "-i", joined, "-frames:v", "1", out).CombinedOutput(); err != nil {
		t.Fatalf("extract frame: %v %s", err, b)
	}
	f, _ := os.Open(out)
	defer func() { _ = f.Close() }()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestBurnedInLogo(t *testing.T) {
	tl := tools(t)
	ctx := context.Background()
	src := testdata("sample_720p.mp4")
	p := PlanLadder(1280, 720)[1] // 720p
	logo, _ := filepath.Abs(testdata("watermark.png"))
	positions := []struct {
		pos  string
		x, y int // a point inside the expected logo area
	}{
		{"top-right", 1280 - 28 - 20, 28 + 10},
		{"bottom-left", 28 + 20, 720 - 28 - 10},
	}
	for _, c := range positions {
		t.Run(c.pos, func(t *testing.T) {
			dir := t.TempDir()
			ov := &Overlay{Path: logo, Position: c.pos, Opacity: 1, Scale: 0.2} // 256 px wide, red
			if err := tl.Transcode(ctx, src, p, true, dir, ov); err != nil {
				t.Fatal(err)
			}
			if _, err := InspectRendition(dir, true); err != nil {
				t.Fatal(err)
			}
			r, g, b, _ := firstFrame(t, tl, dir).At(c.x, c.y).RGBA()
			if r>>8 < 180 || g>>8 > 80 || b>>8 > 80 {
				t.Fatalf("pixel at (%d,%d) = %d,%d,%d; want logo red", c.x, c.y, r>>8, g>>8, b>>8)
			}
		})
	}
	args := strings.Join(tl.TranscodeArgs(src, p, true, "/w", &Overlay{Path: "/l.png", Position: "top-left", Opacity: 0.5, Scale: 0.1}), " ")
	for _, want := range []string{"-f png_pipe -i file:/l.png", "-filter_complex", "colorchannelmixer=aa=0.500", "overlay=28:28", "-map [v]"} {
		if !strings.Contains(args, want) {
			t.Errorf("args missing %q: %s", want, args)
		}
	}
}

func TestProbeStreamsAndSubtitleKinds(t *testing.T) {
	out := []byte(`{"format":{"format_name":"matroska,webm","duration":"10.0"},"streams":[
	 {"codec_type":"video","codec_name":"h264","width":640,"height":360,"avg_frame_rate":"25/1"},
	 {"codec_type":"audio","codec_name":"aac","channels":2,"sample_rate":"48000","tags":{"language":"uzb","title":"Asl \"ovoz\"\u0007"},"disposition":{"default":1}},
	 {"codec_type":"audio","codec_name":"ac3","channels":6,"sample_rate":"48000","tags":{"language":"rus"}},
	 {"codec_type":"subtitle","codec_name":"subrip","tags":{"language":"uzb"}},
	 {"codec_type":"subtitle","codec_name":"hdmv_pgs_subtitle","tags":{"language":"rus"}},
	 {"codec_type":"subtitle","codec_name":"dvd_subtitle","disposition":{"forced":1}}]}`)
	r, err := parseProbe(out, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.AudioStreams) != 2 || r.AudioStreams[0].Language != "uzb" || r.AudioStreams[0].Title != "Asl ovoz" || !r.AudioStreams[0].Default ||
		r.AudioStreams[1].Index != 1 || r.AudioStreams[1].Channels != 6 || !r.HasAudio || r.AudioCodec != "aac" {
		t.Fatalf("audio: %+v", r.AudioStreams)
	}
	if len(r.SubtitleStreams) != 3 || r.SubtitleStreams[2].Index != 2 || !r.SubtitleStreams[2].Forced {
		t.Fatalf("subtitles: %+v", r.SubtitleStreams)
	}
	for i, want := range []string{"text", "image", "image"} {
		c := r.SubtitleStreams[i].Codec
		got := map[bool]string{true: "text", false: "other"}[TextSubtitleCodecs[c]]
		if ImageSubtitleCodecs[c] {
			got = "image"
		}
		if got != want {
			t.Errorf("stream %d (%s): %s, want %s", i, c, got, want)
		}
	}
	// an audio-only file is fine for ProbeAudio, not for a video upload
	if _, err := parseProbe([]byte(`{"format":{"format_name":"mp3","duration":"3"},"streams":[{"codec_type":"audio","codec_name":"mp3"}]}`), true); !IsInvalidInput(err) {
		t.Error("audio-only accepted as a video")
	}
	if r, err := parseProbe([]byte(`{"format":{"format_name":"mp3","duration":"3"},"streams":[{"codec_type":"audio","codec_name":"mp3"}]}`), false); err != nil || len(r.AudioStreams) != 1 {
		t.Errorf("audio-only probe: %+v %v", r, err)
	}
}
