// Package docsmd converts the small Markdown subset used by the customer documentation guides
// (docs-site/guides) to HTML. Escape by default: every piece of text and every attribute value is
// HTML-escaped unless it comes from one of the constructs below, raw HTML is shown as text, and
// links are kept only for http, https, mailto and #anchor targets.
//
// Supported subset:
//
//	# … ####           headings (id = slug of the text, or an explicit trailing {#id})
//	paragraphs         consecutive lines; a blank line ends them
//	- item / 1. item   one level of unordered / ordered lists
//	> text             a note block (consecutive lines)
//	```lang info       fenced code; lang and info are passed to Options.Code
//	| a | b |          tables: a header row, a |---| separator row, body rows
//	`code` **bold** *italic* [text](url)   inline
package docsmd

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
)

// Heading is a heading found in the document (for the navigation).
type Heading struct {
	Level int
	ID    string
	Text  string
}

// Options customise the conversion.
type Options struct {
	// IDPrefix is prepended to generated heading ids (e.g. "uz-").
	IDPrefix string
	// Code renders a fenced code block; ok=false falls back to an escaped <pre><code>.
	Code func(lang, info, body string) (htmlOut string, ok bool)
}

var (
	headingRe = regexp.MustCompile(`^(#{1,4})\s+(.+?)(?:\s+\{#([a-z0-9][a-z0-9-]{0,63})\})?\s*$`)
	olRe      = regexp.MustCompile(`^\d{1,3}\.\s+(.*)$`)
	langRe    = regexp.MustCompile(`^[a-z0-9_+-]{0,20}$`)
	sepRe     = regexp.MustCompile(`^\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)*\|?$`)
)

// Render converts src.
func Render(src string, o Options) (string, []Heading, error) {
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	var b strings.Builder
	var heads []Heading
	used := map[string]bool{}
	i := 0
	for i < len(lines) {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			i++
		case strings.HasPrefix(trimmed, "```"):
			info := strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
			lang, rest, _ := strings.Cut(info, " ")
			if !langRe.MatchString(lang) {
				return "", nil, fmt.Errorf("line %d: bad code language %q", i+1, lang)
			}
			var body []string
			i++
			for i < len(lines) && strings.TrimSpace(lines[i]) != "```" {
				body = append(body, lines[i])
				i++
			}
			if i == len(lines) {
				return "", nil, fmt.Errorf("unterminated code block")
			}
			i++
			text := strings.Join(body, "\n")
			if o.Code != nil {
				if out, ok := o.Code(lang, strings.TrimSpace(rest), text); ok {
					b.WriteString(out)
					continue
				}
			}
			cls := ""
			if lang != "" {
				cls = ` class="lang-` + lang + `"`
			}
			fmt.Fprintf(&b, "<pre><code%s>%s</code></pre>\n", cls, html.EscapeString(text))
		case headingRe.MatchString(trimmed):
			m := headingRe.FindStringSubmatch(trimmed)
			level := len(m[1])
			id := m[3]
			if id == "" {
				id = Slug(m[2])
			}
			id = o.IDPrefix + id
			for n := 2; used[id]; n++ {
				id = fmt.Sprintf("%s%s-%d", o.IDPrefix, Slug(m[2]), n)
			}
			used[id] = true
			heads = append(heads, Heading{Level: level, ID: id, Text: plain(m[2])})
			fmt.Fprintf(&b, "<h%d id=\"%s\">%s</h%d>\n", level+1, html.EscapeString(id), Inline(m[2]), level+1)
			i++
		case strings.HasPrefix(trimmed, "|") && i+1 < len(lines) && sepRe.MatchString(strings.TrimSpace(lines[i+1])):
			b.WriteString("<div class=\"table-wrap\"><table>\n<thead><tr>")
			for _, c := range cells(trimmed) {
				fmt.Fprintf(&b, "<th>%s</th>", Inline(c))
			}
			b.WriteString("</tr></thead>\n<tbody>\n")
			i += 2
			for i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "|") {
				b.WriteString("<tr>")
				for _, c := range cells(strings.TrimSpace(lines[i])) {
					fmt.Fprintf(&b, "<td>%s</td>", Inline(c))
				}
				b.WriteString("</tr>\n")
				i++
			}
			b.WriteString("</tbody></table></div>\n")
		case strings.HasPrefix(trimmed, "- ") || olRe.MatchString(trimmed):
			ordered := olRe.MatchString(trimmed)
			tag := map[bool]string{true: "ol", false: "ul"}[ordered]
			fmt.Fprintf(&b, "<%s>\n", tag)
			for i < len(lines) {
				t := strings.TrimSpace(lines[i])
				var item string
				switch {
				case !ordered && strings.HasPrefix(t, "- "):
					item = t[2:]
				case ordered && olRe.MatchString(t):
					item = olRe.FindStringSubmatch(t)[1]
				case t != "" && (strings.HasPrefix(lines[i], "  ") || strings.HasPrefix(lines[i], "\t")) && item == "":
					// continuation of the previous item
					s := b.String()
					cut := strings.LastIndex(s, "</li>")
					b.Reset()
					b.WriteString(s[:cut] + " " + Inline(t) + "</li>\n")
					i++
					continue
				default:
					item = ""
				}
				if item == "" {
					break
				}
				fmt.Fprintf(&b, "<li>%s</li>\n", Inline(item))
				i++
			}
			fmt.Fprintf(&b, "</%s>\n", tag)
		case strings.HasPrefix(trimmed, ">"):
			var parts []string
			for i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), ">") {
				parts = append(parts, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[i]), ">")))
				i++
			}
			fmt.Fprintf(&b, "<div class=\"note\" role=\"note\"><p>%s</p></div>\n", Inline(strings.Join(parts, " ")))
		default:
			var parts []string
			for i < len(lines) {
				t := strings.TrimSpace(lines[i])
				if t == "" || strings.HasPrefix(t, "```") || headingRe.MatchString(t) || strings.HasPrefix(t, "- ") ||
					olRe.MatchString(t) || strings.HasPrefix(t, ">") || strings.HasPrefix(t, "|") {
					break
				}
				parts = append(parts, t)
				i++
			}
			fmt.Fprintf(&b, "<p>%s</p>\n", Inline(strings.Join(parts, " ")))
		}
	}
	return b.String(), heads, nil
}

func cells(row string) []string {
	row = strings.TrimSpace(row)
	row = strings.TrimPrefix(row, "|")
	row = strings.TrimSuffix(row, "|")
	// "\|" stays a literal pipe inside a cell
	parts := strings.Split(strings.ReplaceAll(row, `\|`, "\x00"), "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(strings.ReplaceAll(parts[i], "\x00", "|"))
	}
	return parts
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// Slug makes an anchor id from text (ASCII letters and digits; Uzbek/Cyrillic letters are
// transliterated roughly so ids stay readable).
func Slug(s string) string {
	s = strings.ToLower(plain(s))
	r := strings.NewReplacer("oʻ", "o", "gʻ", "g", "ʼ", "", "'", "", "`", "", "ш", "sh", "ч", "ch", "ю", "yu", "я", "ya",
		"ё", "yo", "ж", "j", "х", "x", "ц", "ts", "щ", "sh", "ы", "i", "э", "e", "й", "y", "а", "a", "б", "b", "в", "v",
		"г", "g", "д", "d", "е", "e", "з", "z", "и", "i", "к", "k", "л", "l", "м", "m", "н", "n", "о", "o", "п", "p",
		"р", "r", "с", "s", "т", "t", "у", "u", "ф", "f", "ь", "", "ъ", "")
	s = slugRe.ReplaceAllString(r.Replace(s), "-")
	s = strings.Trim(s, "-")
	if s == "" {
		s = "section"
	}
	if len(s) > 60 {
		s = strings.TrimRight(s[:60], "-")
	}
	return s
}

// plain strips inline markup for text use (navigation, slugs).
func plain(s string) string {
	s = linkRe.ReplaceAllString(s, "$1")
	return strings.NewReplacer("**", "", "`", "", "*", "").Replace(s)
}

var linkRe = regexp.MustCompile(`\[([^\]]*)\]\(([^)\s]*)\)`)

// SafeURL reports whether a link target may be emitted: http, https, mailto or #anchor.
func SafeURL(raw string) bool {
	if strings.HasPrefix(raw, "#") {
		return regexp.MustCompile(`^#[A-Za-z0-9_-]{1,80}$`).MatchString(raw)
	}
	u, err := url.Parse(raw)
	if err != nil || strings.ContainsAny(raw, "\"'<> \t\n\\") {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return u.Host != ""
	case "mailto":
		return u.Opaque != ""
	}
	return false
}

// Inline converts inline markup of one line. Everything is escaped first; only the markup
// constructs produce tags.
func Inline(s string) string {
	var b strings.Builder
	for len(s) > 0 {
		switch {
		case s[0] == '`':
			end := strings.IndexByte(s[1:], '`')
			if end < 0 {
				b.WriteString(html.EscapeString(s))
				return b.String()
			}
			fmt.Fprintf(&b, "<code>%s</code>", html.EscapeString(s[1:1+end]))
			s = s[2+end:]
		case strings.HasPrefix(s, "**"):
			end := strings.Index(s[2:], "**")
			if end < 0 {
				b.WriteString(html.EscapeString(s))
				return b.String()
			}
			fmt.Fprintf(&b, "<strong>%s</strong>", Inline(s[2:2+end]))
			s = s[4+end:]
		case s[0] == '*' && len(s) > 1 && s[1] != ' ':
			end := strings.IndexByte(s[1:], '*')
			if end < 0 {
				b.WriteString(html.EscapeString(s))
				return b.String()
			}
			fmt.Fprintf(&b, "<em>%s</em>", Inline(s[1:1+end]))
			s = s[2+end:]
		case s[0] == '[':
			loc := linkRe.FindStringSubmatchIndex(s)
			if loc == nil || loc[0] != 0 {
				b.WriteString("[")
				s = s[1:]
				continue
			}
			text, target := s[loc[2]:loc[3]], s[loc[4]:loc[5]]
			if SafeURL(target) {
				rel := ""
				if !strings.HasPrefix(target, "#") && !strings.HasPrefix(target, "mailto:") {
					rel = ` rel="noopener noreferrer"`
				}
				fmt.Fprintf(&b, `<a href="%s"%s>%s</a>`, html.EscapeString(target), rel, Inline(text))
			} else {
				b.WriteString(Inline(text)) // unsafe target: keep the text only
			}
			s = s[loc[1]:]
		default:
			next := strings.IndexAny(s, "`*[")
			if next < 0 {
				next = len(s)
			}
			if next == 0 {
				next = 1
			}
			b.WriteString(html.EscapeString(s[:next]))
			s = s[next:]
		}
	}
	return b.String()
}
