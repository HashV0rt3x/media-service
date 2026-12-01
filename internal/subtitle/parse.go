package subtitle

import (
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Limits for uploaded subtitle files.
const (
	MaxFileBytes = 2 << 20 // 2 MiB
	MaxCues      = 20000
	maxCueRunes  = 2000
)

// Formats reported by Parse.
const (
	FormatSRT    = "srt"
	FormatWebVTT = "webvtt"
)

// Cue is one subtitle cue with sanitised WebVTT payload text (only <b>, <i>, <u> tags,
// everything else escaped).
type Cue struct {
	Start, End time.Duration
	Text       string
}

// Doc is a parsed subtitle file.
type Doc struct {
	Format   string
	Encoding string
	Cues     []Cue
	Dropped  int // cues that were empty after sanitising
}

// ParseError points at the line that could not be parsed (1-based).
type ParseError struct {
	Line int
	Msg  string
}

func (e *ParseError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("line %d: %s", e.Line, e.Msg)
	}
	return e.Msg
}

func perr(line int, format string, a ...any) error {
	return &ParseError{Line: line, Msg: fmt.Sprintf(format, a...)}
}

// Parse decodes, parses and sanitises an SRT or WebVTT file (detected by content).
func Parse(b []byte) (Doc, error) {
	if len(b) == 0 {
		return Doc{}, perr(0, "the file is empty")
	}
	if len(b) > MaxFileBytes {
		return Doc{}, perr(0, "the file is larger than %d MiB", MaxFileBytes>>20)
	}
	text, enc := Decode(b)
	lines := strings.Split(text, "\n")
	doc := Doc{Encoding: enc}
	var raw []rawCue
	var err error
	if isWebVTT(lines) {
		doc.Format = FormatWebVTT
		raw, err = parseVTT(lines)
	} else {
		doc.Format = FormatSRT
		raw, err = parseSRT(lines)
	}
	if err != nil {
		return Doc{}, err
	}
	for _, rc := range raw {
		t := Sanitize(rc.text)
		if t == "" {
			doc.Dropped++
			continue
		}
		doc.Cues = append(doc.Cues, Cue{Start: rc.start, End: rc.end, Text: t})
	}
	if len(doc.Cues) == 0 {
		return Doc{}, perr(0, "the file has no subtitle cues")
	}
	return doc, nil
}

type rawCue struct {
	start, end time.Duration
	text       string
}

func isWebVTT(lines []string) bool {
	first := strings.TrimLeft(lines[0], "\uFEFF")
	return first == "WEBVTT" || strings.HasPrefix(first, "WEBVTT ") || strings.HasPrefix(first, "WEBVTT\t")
}

// SRT timestamps are lenient about digits and the decimal separator; WebVTT's are strict.
var (
	srtTime = regexp.MustCompile(`^\s*(\d{1,3}):(\d{1,2}):(\d{1,2})[,.](\d{1,3})\s*-->\s*(\d{1,3}):(\d{1,2}):(\d{1,2})[,.](\d{1,3})(?:\s.*)?$`)
	vttTime = regexp.MustCompile(`^((?:\d{1,3}:)?\d{2}:\d{2}\.\d{3})[ \t]+-->[ \t]+((?:\d{1,3}:)?\d{2}:\d{2}\.\d{3})(?:[ \t].*)?$`)
	digits  = regexp.MustCompile(`^\s*\d+\s*$`)
)

func srtStamp(h, m, s, frac string) (time.Duration, bool) {
	hh, _ := strconv.Atoi(h)
	mm, _ := strconv.Atoi(m)
	ss, _ := strconv.Atoi(s)
	for len(frac) < 3 {
		frac += "0"
	}
	ms, _ := strconv.Atoi(frac)
	if mm > 59 || ss > 59 {
		return 0, false
	}
	return time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute + time.Duration(ss)*time.Second + time.Duration(ms)*time.Millisecond, true
}

func vttStamp(v string) (time.Duration, bool) {
	parts := strings.Split(v, ":")
	if len(parts) == 2 {
		parts = append([]string{"0"}, parts...)
	}
	sec, frac, _ := strings.Cut(parts[2], ".")
	return srtStamp(parts[0], parts[1], sec, frac)
}

func parseSRT(lines []string) ([]rawCue, error) {
	var out []rawCue
	i := 0
	for i < len(lines) {
		if strings.TrimSpace(strings.TrimPrefix(lines[i], "\uFEFF")) == "" {
			i++
			continue
		}
		line := strings.TrimPrefix(lines[i], "\uFEFF")
		if digits.MatchString(line) && !srtTime.MatchString(line) {
			i++ // cue number
			if i >= len(lines) {
				return nil, perr(i, "cue number without a timestamp line")
			}
			line = lines[i]
		}
		m := srtTime.FindStringSubmatch(line)
		if m == nil {
			if digits.MatchString(lines[max(i-1, 0)]) && i > 0 {
				return nil, perr(i+1, "expected a timestamp line like 00:00:01,000 --> 00:00:04,000")
			}
			return nil, perr(i+1, "expected a cue number or a timestamp line like 00:00:01,000 --> 00:00:04,000")
		}
		start, ok1 := srtStamp(m[1], m[2], m[3], m[4])
		end, ok2 := srtStamp(m[5], m[6], m[7], m[8])
		if !ok1 || !ok2 {
			return nil, perr(i+1, "invalid time (minutes and seconds must be below 60)")
		}
		if end < start {
			return nil, perr(i+1, "the end time is before the start time")
		}
		tl := i + 1
		i++
		var text []string
		for i < len(lines) && strings.TrimSpace(lines[i]) != "" {
			text = append(text, lines[i])
			i++
		}
		if len(out) >= MaxCues {
			return nil, perr(tl, "too many cues (limit %d)", MaxCues)
		}
		if end > start {
			out = append(out, rawCue{start: start, end: end, text: strings.Join(text, "\n")})
		}
	}
	if len(out) == 0 {
		return nil, perr(0, "the file has no subtitle cues")
	}
	return out, nil
}

func parseVTT(lines []string) ([]rawCue, error) {
	var out []rawCue
	i := 1
	for i < len(lines) && strings.TrimSpace(lines[i]) != "" { // header lines
		i++
	}
	for i < len(lines) {
		if strings.TrimSpace(lines[i]) == "" {
			i++
			continue
		}
		first := lines[i]
		if first == "NOTE" || strings.HasPrefix(first, "NOTE ") || strings.HasPrefix(first, "NOTE\t") ||
			first == "STYLE" || strings.HasPrefix(first, "STYLE ") || first == "REGION" || strings.HasPrefix(first, "REGION ") {
			for i < len(lines) && strings.TrimSpace(lines[i]) != "" {
				i++
			}
			continue
		}
		if !strings.Contains(first, "-->") { // cue identifier
			i++
			if i >= len(lines) || strings.TrimSpace(lines[i]) == "" {
				return nil, perr(i, "cue identifier without a timestamp line")
			}
		}
		m := vttTime.FindStringSubmatch(strings.TrimSpace(lines[i]))
		if m == nil {
			return nil, perr(i+1, "expected a timestamp line like 00:00:01.000 --> 00:00:04.000")
		}
		start, ok1 := vttStamp(m[1])
		end, ok2 := vttStamp(m[2])
		if !ok1 || !ok2 {
			return nil, perr(i+1, "invalid time (minutes and seconds must be below 60)")
		}
		if end < start {
			return nil, perr(i+1, "the end time is before the start time")
		}
		tl := i + 1
		i++
		var text []string
		for i < len(lines) && strings.TrimSpace(lines[i]) != "" {
			if strings.Contains(lines[i], "-->") {
				return nil, perr(i+1, "missing blank line before the next cue")
			}
			text = append(text, lines[i])
			i++
		}
		if len(out) >= MaxCues {
			return nil, perr(tl, "too many cues (limit %d)", MaxCues)
		}
		if end > start {
			out = append(out, rawCue{start: start, end: end, text: strings.Join(text, "\n")})
		}
	}
	if len(out) == 0 {
		return nil, perr(0, "the file has no subtitle cues")
	}
	return out, nil
}

var (
	allowedTag = regexp.MustCompile(`^(/?)([biuBIU])(?:\.[A-Za-z0-9_.-]*)?$`)
	assTag     = regexp.MustCompile(`\{\\[^}]*\}`) // SSA override codes some SRT files carry: {\an8}
	tagName    = regexp.MustCompile(`^/?\s*([A-Za-z][A-Za-z0-9]*)`)
)

// Sanitize reduces cue text to plain text plus balanced <b>, <i> and <u> tags. Every other
// tag is removed (the content of <script> and <style> entirely), character references are
// decoded and &, < and > re-escaped, control characters dropped, lines trimmed.
func Sanitize(s string) string {
	s = assTag.ReplaceAllString(s, "")
	var out strings.Builder
	var stack []string
	text := func(t string) {
		t = html.UnescapeString(t)
		var b strings.Builder
		for _, r := range t {
			switch {
			case r == '\n':
				b.WriteRune(r)
			case r == '\t' || r == ' ':
				b.WriteByte(' ')
			case r == '&':
				b.WriteString("&amp;")
			case r == '<':
				b.WriteString("&lt;")
			case r == '>':
				b.WriteString("&gt;")
			case unicode.IsControl(r) || r == '\uFEFF' || r == '�':
			default:
				b.WriteRune(r)
			}
		}
		out.WriteString(b.String())
	}
	for len(s) > 0 {
		lt := strings.IndexByte(s, '<')
		if lt < 0 {
			text(s)
			break
		}
		text(s[:lt])
		if lt+1 >= len(s) || !(isLetter(s[lt+1]) || s[lt+1] == '/') { // "1 < 2" is text
			text("<")
			s = s[lt+1:]
			continue
		}
		gt := strings.IndexByte(s[lt:], '>')
		if gt < 0 { // a lone '<' is text
			text(s[lt:])
			break
		}
		tag := strings.TrimSpace(s[lt+1 : lt+gt])
		s = s[lt+gt+1:]
		if m := allowedTag.FindStringSubmatch(tag); m != nil {
			name := strings.ToLower(m[2])
			if m[1] == "" {
				stack = append(stack, name)
				out.WriteString("<" + name + ">")
				continue
			}
			for k := len(stack) - 1; k >= 0; k-- { // close up to the matching open tag
				if stack[k] == name {
					for j := len(stack) - 1; j >= k; j-- {
						out.WriteString("</" + stack[j] + ">")
					}
					stack = stack[:k]
					break
				}
			}
			continue
		}
		if m := tagName.FindStringSubmatch(tag); m != nil && !strings.HasPrefix(tag, "/") {
			if n := strings.ToLower(m[1]); n == "script" || n == "style" {
				end := strings.Index(strings.ToLower(s), "</"+n)
				if end < 0 {
					s = ""
				} else if gt := strings.IndexByte(s[end:], '>'); gt >= 0 {
					s = s[end+gt+1:]
				} else {
					s = ""
				}
			}
		}
	}
	for k := len(stack) - 1; k >= 0; k-- {
		out.WriteString("</" + stack[k] + ">")
	}
	// Trim lines and drop empty ones; a line holding only tags ("<i>" before the text line,
	// "</i>" after it) is merged into its neighbour so the tags stay balanced.
	var lines []string
	carry := ""
	for _, l := range strings.Split(out.String(), "\n") {
		l = carry + spaces.ReplaceAllString(strings.TrimSpace(l), " ")
		carry = ""
		switch {
		case l == "":
		case onlyTags(l) && strings.Contains(strings.ReplaceAll(l, "</", ""), "<"):
			carry = l // opening tags: prefix of the next line
		case onlyTags(l):
			if len(lines) > 0 {
				lines[len(lines)-1] += l
			}
		default:
			lines = append(lines, l)
		}
	}
	res := strings.Join(lines, "\n")
	for prev := ""; prev != res; {
		prev = res
		res = emptyPair.ReplaceAllString(res, "")
	}
	if onlyTags(res) {
		return ""
	}
	if r := []rune(res); len(r) > maxCueRunes {
		res = Sanitize(string(r[:maxCueRunes])) // re-balance after the cut
	}
	return res
}

var (
	emptyTags = regexp.MustCompile(`</?[biu]>`)
	emptyPair = regexp.MustCompile(`<b></b>|<i></i>|<u></u>`)
	spaces    = regexp.MustCompile(` {2,}`)
)

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

func onlyTags(l string) bool { return strings.TrimSpace(emptyTags.ReplaceAllString(l, "")) == "" }
