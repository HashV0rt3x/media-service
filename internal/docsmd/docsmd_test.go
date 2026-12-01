package docsmd

import (
	"html"
	"regexp"
	"strings"
	"testing"
)

func render(t *testing.T, src string) string {
	t.Helper()
	out, _, err := Render(src, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestConstructs(t *testing.T) {
	out, heads, err := Render("# Tezkor boshlash\n\nMatn **qalin** va *kursiv*, `kod` va [havola](https://example.com/a?b=1&c=2).\n\n"+
		"## Yuklash {#upload}\n\n- bir\n- ikki\n\n1. birinchi\n2. ikkinchi\n\n> Eslatma: diqqat\n\n| A | B |\n|---|---|\n| `x` | y \\| z |\n\n"+
		"```json\n{\"a\": \"<b>\"}\n```\n", Options{IDPrefix: "uz-"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<h2 id="uz-tezkor-boshlash">Tezkor boshlash</h2>`, `<h3 id="uz-upload">Yuklash</h3>`,
		`<strong>qalin</strong>`, `<em>kursiv</em>`, `<code>kod</code>`,
		`<a href="https://example.com/a?b=1&amp;c=2" rel="noopener noreferrer">havola</a>`,
		"<ul>\n<li>bir</li>\n<li>ikki</li>\n</ul>", "<ol>\n<li>birinchi</li>\n<li>ikkinchi</li>\n</ol>",
		`<div class="note" role="note"><p>Eslatma: diqqat</p></div>`,
		`<th>A</th><th>B</th>`, `<td><code>x</code></td><td>y | z</td>`,
		`<pre><code class="lang-json">{&#34;a&#34;: &#34;&lt;b&gt;&#34;}</code></pre>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if len(heads) != 2 || heads[1].ID != "uz-upload" || heads[0].Text != "Tezkor boshlash" {
		t.Errorf("headings %+v", heads)
	}
}

// Malicious input: nothing may produce a tag, an event handler or a dangerous URL.
func TestMaliciousInput(t *testing.T) {
	cases := []string{
		"<script>alert(1)</script>",
		"Hello <img src=x onerror=alert(1)>",
		"[click](javascript:alert(1))",
		"[click](JaVaScRiPt:alert(1))",
		"[click](data:text/html;base64,PHNjcmlwdD4=)",
		"[click](vbscript:msgbox(1))",
		"[click](//evil.example/x)",
		`[click](https://ok.example/" onmouseover="alert(1))`,
		"[click](https://ok.example/a\"onclick=alert(1))",
		"[x](#\" onclick=\"alert(1))",
		"**<b onclick=x>bold</b>**",
		"`</code><script>alert(1)</script>`",
		"| <svg onload=alert(1)> | b |\n|---|---|\n| <iframe src=javascript:alert(1)> | c |",
		"# <script>x</script> {#ok}",
		"> <a href=\"javascript:alert(1)\">note</a>",
		"- <style>body{display:none}</style>",
		"```\"><script>alert(1)</script>\n```",
		"&lt;script&gt; already escaped & <",
	}
	tag := regexp.MustCompile(`(?i)<(script|img|svg|iframe|style|b |a href="javascript)`)
	for _, c := range cases {
		out, _, err := Render(c, Options{})
		if err != nil {
			continue // rejected input is fine
		}
		markup := stripText(out)
		if tag.MatchString(out) || regexp.MustCompile(`(?i)\son[a-z]+=`).MatchString(markup) {
			t.Errorf("unsafe output for %q:\n%s", c, out)
		}
		for _, m := range regexp.MustCompile(`href="([^"]*)"`).FindAllStringSubmatch(markup, -1) {
			if !SafeURL(html.UnescapeString(m[1])) {
				t.Errorf("unsafe link %q for %q", m[1], c)
			}
		}
	}
	if out := render(t, "[x](mailto:support@example.com)"); !strings.Contains(out, `href="mailto:support@example.com"`) {
		t.Errorf("mailto: %s", out)
	}
	if out := render(t, "[x](#webhooks)"); !strings.Contains(out, `href="#webhooks"`) {
		t.Errorf("anchor: %s", out)
	}
}

// stripText removes escaped text so only real markup remains for the attribute check.
func stripText(s string) string {
	return regexp.MustCompile(`>[^<]*<`).ReplaceAllString(s, "><")
}

func TestCodeHook(t *testing.T) {
	out, _, err := Render("```curl run=10 expect=201\ncurl {{BASE_URL}}\n```", Options{Code: func(lang, info, body string) (string, bool) {
		return "[" + lang + "|" + info + "|" + body + "]", lang == "curl"
	}})
	if err != nil || out != "[curl|run=10 expect=201|curl {{BASE_URL}}]" {
		t.Fatalf("hook: %q %v", out, err)
	}
	if _, _, err := Render("```\nnever closed", Options{}); err == nil {
		t.Fatal("unterminated fence accepted")
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{"Tezkor boshlash": "tezkor-boshlash", "Oʻrnatish va gʻoya": "ornatish-va-goya",
		"Ошибки и лимиты": "oshibki-i-limiti", "POST /v1/videos": "post-v1-videos", "<script>": "script"} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}
