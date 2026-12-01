package subtitle

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

const ms = time.Millisecond

func utf16Bytes(s string, bigEndian, bom bool) []byte {
	var out []byte
	if bom {
		if bigEndian {
			out = append(out, 0xFE, 0xFF)
		} else {
			out = append(out, 0xFF, 0xFE)
		}
	}
	for _, u := range utf16.Encode([]rune(s)) {
		if bigEndian {
			out = append(out, byte(u>>8), byte(u))
		} else {
			out = append(out, byte(u), byte(u>>8))
		}
	}
	return out
}

// to1251 is the inverse of the decoder table, for building test input.
func to1251(t *testing.T, s string) []byte {
	t.Helper()
	inv := map[rune]byte{}
	for i, r := range cp1251 {
		inv[r] = byte(0x80 + i)
	}
	var out []byte
	for _, r := range s {
		switch {
		case r < 0x80:
			out = append(out, byte(r))
		case r >= 0x0410 && r <= 0x044F:
			out = append(out, byte(0xC0+r-0x0410))
		default:
			b, ok := inv[r]
			if !ok {
				t.Fatalf("%q not in windows-1251", r)
			}
			out = append(out, b)
		}
	}
	return out
}

const ruSRT = "1\r\n00:00:01,000 --> 00:00:03,500\r\nПривет, мир!\r\nЁжик «в тумане» — №1\r\n\r\n2\r\n00:00:04,000 --> 00:00:06,000\r\nСпасибо\r\n"
const uzSRT = "1\n00:00:00,500 --> 00:00:02,000\nOʻzbekiston — gʻalaba, maʼlumot\n\n2\n00:00:02,500 --> 00:00:04,000\nЎзбекистон, қўшиқ, ғалаба\n"

func TestEncodings(t *testing.T) {
	want := []string{"Привет, мир!\nЁжик «в тумане» — №1", "Спасибо"}
	for _, tc := range []struct {
		name string
		in   []byte
		enc  string
	}{
		{"utf-8", []byte(ruSRT), EncUTF8},
		{"utf-8 bom", append([]byte{0xEF, 0xBB, 0xBF}, ruSRT...), EncUTF8BOM},
		{"windows-1251", to1251(t, ruSRT), EncWindows1251},
		{"utf-16le bom", utf16Bytes(ruSRT, false, true), EncUTF16LE},
		{"utf-16be bom", utf16Bytes(ruSRT, true, true), EncUTF16BE},
		{"utf-16le no bom", utf16Bytes(ruSRT, false, false), EncUTF16LE},
	} {
		d, err := Parse(tc.in)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if d.Encoding != tc.enc || d.Format != FormatSRT || len(d.Cues) != 2 {
			t.Fatalf("%s: %+v", tc.name, d)
		}
		for i, c := range d.Cues {
			if c.Text != want[i] {
				t.Errorf("%s cue %d: %q, want %q", tc.name, i, c.Text, want[i])
			}
		}
		if d.Cues[0].Start != time.Second || d.Cues[0].End != 3500*ms {
			t.Errorf("%s: times %v %v", tc.name, d.Cues[0].Start, d.Cues[0].End)
		}
	}
}

func TestUzbekCharactersPreserved(t *testing.T) {
	d, err := Parse([]byte(uzSRT))
	if err != nil {
		t.Fatal(err)
	}
	if d.Cues[0].Text != "Oʻzbekiston — gʻalaba, maʼlumot" {
		t.Errorf("latin: %q", d.Cues[0].Text)
	}
	if d.Cues[1].Text != "Ўзбекистон, қўшиқ, ғалаба" {
		t.Errorf("cyrillic: %q", d.Cues[1].Text)
	}
	out := WebVTT(d.Cues)
	if !strings.Contains(out, "Oʻzbekiston — gʻalaba, maʼlumot") {
		t.Errorf("webvtt lost characters: %q", out)
	}
	// The same file saved as UTF-16 (Windows Notepad "Unicode") keeps them too.
	d16, err := Parse(utf16Bytes(uzSRT, false, true))
	if err != nil || d16.Cues[0].Text != d.Cues[0].Text || d16.Cues[1].Text != d.Cues[1].Text {
		t.Errorf("utf-16: %+v %v", d16, err)
	}
}

func TestSanitizeMaliciousSRT(t *testing.T) {
	evil := "1\n00:00:01,000 --> 00:00:02,000\n<script>alert(document.cookie)</script>Salom <b onclick=\"steal()\">qalin</b>\n" +
		"<img src=x onerror=alert(1)><font color=\"red\">qizil</font> <i>kursiv</i> <U>osti</U>\n" +
		"&lt;script&gt;alert(2)&lt;/script&gt; <a href=\"javascript:alert(3)\">havola</a> {\\an8}<style>body{}</style>\n\n" +
		"2\n00:00:03,000 --> 00:00:04,000\n<script>only()</script>\n\n" +
		"3\n00:00:05,000 --> 00:00:06,000\n<b><i>ikki</b> qavat</i> <SCRIPT SRC=//x.y/z></SCRIPT> <iframe src=//x>tashqi</iframe> <c.yellow>rang</c> <v Ali>ovoz</v>\n"
	d, err := Parse([]byte(evil))
	if err != nil {
		t.Fatal(err)
	}
	if d.Dropped != 1 || len(d.Cues) != 2 {
		t.Fatalf("cues %d dropped %d: %+v", len(d.Cues), d.Dropped, d.Cues)
	}
	want0 := "Salom qalin\nqizil <i>kursiv</i> <u>osti</u>\n&lt;script&gt;alert(2)&lt;/script&gt; havola"
	if d.Cues[0].Text != want0 {
		t.Errorf("cue 1:\n got %q\nwant %q", d.Cues[0].Text, want0)
	}
	want1 := "<b><i>ikki</i></b> qavat tashqi rang ovoz"
	if d.Cues[1].Text != want1 {
		t.Errorf("cue 3:\n got %q\nwant %q", d.Cues[1].Text, want1)
	}
	for _, c := range d.Cues {
		low := strings.ToLower(c.Text)
		for _, bad := range []string{"<script", "<img", "<a ", "<font", "<iframe", "onerror", "onclick", "javascript:alert(3)", "<style", "<c", "<v", "-->"} {
			if strings.Contains(low, bad) {
				t.Errorf("%q survived in %q", bad, c.Text)
			}
		}
	}
}

func TestSanitize(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                    "plain",
		"a & b < c > d":            "a &amp; b &lt; c &gt; d",
		"&amp;&nbsp;&#39;&#x41;":   "&amp; 'A",
		"<i>\nline</i>":            "<i>line</i>",
		"<b>bold\n</b>":            "<b>bold</b>",
		"<b>unclosed":              "<b>unclosed</b>",
		"</i>stray":                "stray",
		"<b></b>":                  "",
		"  spaced   out  ":         "spaced out",
		"a\x00b\x07c\u200bd":       "abc\u200bd",
		"x --> y":                  "x --&gt; y",
		"<i.loud.red>class</i>":    "<i>class</i>",
		"<":                        "&lt;",
		"1 < 2 and 3>1":            "1 &lt; 2 and 3&gt;1",
		"<scr<script>ipt>alert(1)": "ipt&gt;alert(1)",
		"line1\n\n\nline2":         "line1\nline2",
	} {
		if got := Sanitize(in); got != want {
			t.Errorf("Sanitize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseErrorsHaveLineNumbers(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		line int
		msg  string
	}{
		{"bad timestamp", "1\n00:00:01,000 --> 00:00:02,000\nok\n\n2\n00:00:03 --> 00:00:04,000\nbad\n", 6, "timestamp"},
		{"garbage", "1\n00:00:01,000 --> 00:00:02,000\nok\n\nhello world\n", 5, "cue number or a timestamp"},
		{"end before start", "1\n00:00:05,000 --> 00:00:02,000\nx\n", 2, "before the start"},
		{"minutes", "1\n00:61:00,000 --> 00:62:00,000\nx\n", 2, "below 60"},
		{"vtt bad stamp", "WEBVTT\n\n00:01.000 --> 00:02.000\nok\n\nid\n00:03,000 --> 00:04.000\nx\n", 7, "timestamp"},
		{"vtt no blank line", "WEBVTT\n\n00:01.000 --> 00:02.000\nok\n00:03.000 --> 00:04.000\nx\n", 5, "blank line"},
	} {
		_, err := Parse([]byte(tc.in))
		var pe *ParseError
		if !errors.As(err, &pe) || pe.Line != tc.line || !strings.Contains(pe.Error(), tc.msg) {
			t.Errorf("%s: %v (want line %d, %q)", tc.name, err, tc.line, tc.msg)
		}
	}
	for _, in := range []string{"", "\n\n", "WEBVTT\n\nNOTE only a note\n"} {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
	if _, err := Parse(make([]byte, MaxFileBytes+1)); err == nil {
		t.Error("oversized file accepted")
	}
}

func TestWebVTTInput(t *testing.T) {
	in := "WEBVTT - Kind: captions\nLanguage: ru\n\nNOTE comment\nspans lines\n\nSTYLE\n::cue { color: red }\n\n" +
		"intro\n00:01.250 --> 00:03.000 align:start position:10%\n<v Teacher>Hello</v> <b>world</b>\n\n" +
		"01:00:00.000 --> 01:00:01.000\nlate\n"
	d, err := Parse([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if d.Format != FormatWebVTT || len(d.Cues) != 2 || d.Cues[0].Text != "Hello <b>world</b>" ||
		d.Cues[0].Start != 1250*ms || d.Cues[1].Start != time.Hour {
		t.Fatalf("%+v", d)
	}
	// round trip through the canonical form
	d2, err := Parse([]byte(WebVTT(d.Cues)))
	if err != nil || len(d2.Cues) != 2 || d2.Cues[0] != d.Cues[0] || d2.Cues[1] != d.Cues[1] {
		t.Fatalf("round trip: %+v %v", d2, err)
	}
}

func TestShift(t *testing.T) {
	cues := []Cue{{0, time.Second, "a"}, {2 * time.Second, 3 * time.Second, "b"}, {5 * time.Second, 6 * time.Second, "c"}}
	got := Shift(cues, 1500*ms)
	if got[0].Start != 1500*ms || got[2].End != 7500*ms {
		t.Errorf("+1.5s: %+v", got)
	}
	got = Shift(cues, -2500*ms)
	if len(got) != 2 || got[0].Start != 0 || got[0].End != 500*ms || got[1].Start != 2500*ms {
		t.Errorf("-2.5s: %+v", got)
	}
	if cues[0].Start != 0 {
		t.Error("input modified")
	}
}

func TestSegments(t *testing.T) {
	cues := []Cue{{time.Second, 2 * time.Second, "one"}, {29 * time.Second, 31 * time.Second, "across"}, {62 * time.Second, 64 * time.Second, "last"}}
	segs, pl := Segments(cues, 65*time.Second)
	if len(segs) != 3 {
		t.Fatalf("%d segments", len(segs))
	}
	if !strings.Contains(segs[0].Body, "across") || !strings.Contains(segs[1].Body, "across") || strings.Contains(segs[1].Body, "one") ||
		!strings.Contains(segs[2].Body, "00:01:02.000 --> 00:01:04.000\nlast") {
		t.Errorf("segments: %+v", segs)
	}
	for _, s := range segs {
		if !strings.HasPrefix(s.Body, "WEBVTT\n\n") {
			t.Errorf("%s header: %q", s.Name, s.Body[:10])
		}
	}
	want := "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:30\n#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-PLAYLIST-TYPE:VOD\n" +
		"#EXTINF:30.000,\nseg_00000.vtt\n#EXTINF:30.000,\nseg_00001.vtt\n#EXTINF:5.000,\nseg_00002.vtt\n#EXT-X-ENDLIST\n"
	if pl != want {
		t.Errorf("playlist:\n%s", pl)
	}
	if segs, _ := Segments(cues[:1], 0); len(segs) != 1 {
		t.Errorf("unknown duration: %d segments", len(segs))
	}
}
