package tracks

import (
	"strings"
	"testing"
)

func TestMasterPlaylist(t *testing.T) {
	vs := []Variant{{Dir: "360p", Width: 640, Height: 360, Bandwidth: 900000, Codecs: "avc1.4d401e,mp4a.40.2"},
		{Dir: "720p", Width: 1280, Height: 720, Bandwidth: 3000000, Codecs: "avc1.640028,mp4a.40.2"}}
	audio := []Media{{Language: "uz", Name: "Oʻzbekcha", URI: "audio/a1/index.m3u8", Default: true, Channels: 2},
		{Language: "ru", Name: "Rus\"\n#EXT-X-INJECT", URI: "audio/a2/index.m3u8", Channels: 2}}
	subs := []Media{{Language: "ru", Name: "Русский (forced)", URI: "subs/s1/index.m3u8", Forced: true}}
	got := string(Master(vs, audio, subs))
	want := "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-INDEPENDENT-SEGMENTS\n" +
		`#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aud",LANGUAGE="uz",NAME="Oʻzbekcha",DEFAULT=YES,AUTOSELECT=YES,CHANNELS="2",URI="audio/a1/index.m3u8"` + "\n" +
		`#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aud",LANGUAGE="ru",NAME="Rus#EXT-X-INJECT",DEFAULT=NO,AUTOSELECT=YES,CHANNELS="2",URI="audio/a2/index.m3u8"` + "\n" +
		`#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID="subs",LANGUAGE="ru",NAME="Русский (forced)",DEFAULT=NO,AUTOSELECT=YES,FORCED=YES,URI="subs/s1/index.m3u8"` + "\n" +
		`#EXT-X-STREAM-INF:BANDWIDTH=900000,RESOLUTION=640x360,CODECS="avc1.4d401e,mp4a.40.2",AUDIO="aud",SUBTITLES="subs"` + "\n360p/index.m3u8\n" +
		`#EXT-X-STREAM-INF:BANDWIDTH=3000000,RESOLUTION=1280x720,CODECS="avc1.640028,mp4a.40.2",AUDIO="aud",SUBTITLES="subs"` + "\n720p/index.m3u8\n"
	if got != want {
		t.Errorf("master:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "\n#EXT-X-INJECT") {
		t.Error("a label broke out of its quoted string")
	}
	// no tracks: plain variants as before Phase 13
	plain := string(Master(vs[:1], nil, nil))
	if strings.Contains(plain, "AUDIO=") || strings.Contains(plain, "SUBTITLES=") || strings.Contains(plain, "EXT-X-MEDIA") {
		t.Errorf("plain master:\n%s", plain)
	}
}

func TestLabelsAndLanguages(t *testing.T) {
	for in, want := range map[string]string{"  Русский  ": "Русский", "O'zbek   tili": "O'zbek tili"} {
		if got, err := CleanLabel(in); err != nil || got != want {
			t.Errorf("CleanLabel(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "   ", `say "hi"`, "a\x07b", strings.Repeat("x", 65)} {
		if _, err := CleanLabel(bad); err == nil {
			t.Errorf("CleanLabel(%q) accepted", bad)
		}
	}
	for in, want := range map[string]string{"RU": "ru", "uzb": "uz", "en-GB": "en", "und": "und"} {
		if got, err := CleanLanguage(in); err != nil || got != want {
			t.Errorf("CleanLanguage(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := CleanLanguage("klingon"); err == nil {
		t.Error("unknown language accepted")
	}
	taken := map[string]bool{"русский": true, "русский 2": true}
	if got := uniqueLabel("Русский", taken); got != "Русский 3" {
		t.Errorf("uniqueLabel: %q", got)
	}
	if got := uniqueLabel(strings.Repeat("y", 64), map[string]bool{strings.Repeat("y", 64): true}); len([]rune(got)) != 64 || !strings.HasSuffix(got, " 2") {
		t.Errorf("long uniqueLabel: %q", got)
	}
	a, b := NewDir('a'), NewDir('a')
	if len(a) != 13 || a[0] != 'a' || a == b || strings.Trim(a[1:], "0123456789abcdefghijklmnopqrstuvwxyz") != "" {
		t.Errorf("NewDir: %q %q", a, b)
	}
}
