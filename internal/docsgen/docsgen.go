// Package docsgen builds the customer documentation page (docs-site/integration.html) from the
// API contracts (docs/api/openapi.yaml, docs/kinescope-compat/kinescope-compat.yaml), the
// examples (docs-site/examples.yaml) and the Markdown guides (docs-site/guides/{uz,en}). The
// output is one self-contained file: one <style>, one <script>, no external requests, so it works
// offline and under a CSP that allows exactly those two hashes. Build tools only — no command
// binary may link this package (kin-openapi, decision D3).
package docsgen

import (
	"bytes"
	_ "embed" // page assets
	"fmt"
	"html"
	"html/template"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"go.yaml.in/yaml/v4"

	"media-service/internal/docsmd"
)

//go:embed assets/page.css
var pageCSS string

//go:embed assets/page.js
var pageJS string

//go:embed assets/page.html
var pageTmpl string

// Langs are the page languages; the first is the default.
var Langs = []string{"uz", "en"}

// Spec files relative to the repository root.
const (
	NativeSpec   = "docs/api/openapi.yaml"
	CompatSpec   = "docs/kinescope-compat/kinescope-compat.yaml"
	ExamplesFile = "docs-site/examples.yaml"
	GuidesDir    = "docs-site/guides"
	ContractFile = "docs/kinescope-compat/contract.md"
	OutputFile   = "docs-site/integration.html"
)

type navItem struct {
	Level int
	ID    string
	Text  string
	Lang  string // "" = both
}

type builder struct {
	root     string
	ex       ExampleFile
	ops      map[string][]Operation // api → operations
	all      map[string]Example     // id → example (operations and snippets)
	commands map[string]string
	emitted  map[string]bool // runnable once per page
	nav      []navItem
	ids      map[string]bool
}

// Build returns the page.
func Build(root string) ([]byte, error) {
	b := &builder{root: root, ops: map[string][]Operation{}, all: map[string]Example{}, commands: map[string]string{},
		emitted: map[string]bool{}, ids: map[string]bool{}}
	raw, err := os.ReadFile(filepath.Join(root, ExamplesFile)) // #nosec G304 -- repository file
	if err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(raw, &b.ex); err != nil {
		return nil, fmt.Errorf("%s: %w", ExamplesFile, err)
	}
	for _, s := range []struct{ api, file string }{{"native", NativeSpec}, {"compat", CompatSpec}} {
		if err := b.loadSpec(s.api, s.file); err != nil {
			return nil, err
		}
	}
	for id := range b.ex.Examples {
		if _, ok := b.all[id]; !ok {
			return nil, fmt.Errorf("%s: example %s has no operation in the specs", ExamplesFile, id)
		}
	}
	for id, sn := range b.ex.Snippets {
		sn.ID = id
		if sn.Method == "" || (sn.Path == "" && sn.URL == "") {
			return nil, fmt.Errorf("snippet %s: method and path (or url) are required", id)
		}
		cmd, err := sn.Command(sn.Method, sn.Path)
		if err != nil {
			return nil, err
		}
		b.all[id], b.commands[id] = sn, cmd
	}
	for id, cmd := range b.commands {
		if strings.Count(cmd, "curl ") != 1 {
			return nil, fmt.Errorf("%s: a runnable example must contain exactly one curl call", id)
		}
		if b.all[id].Expect == 0 {
			return nil, fmt.Errorf("%s: expect (HTTP status) is required", id)
		}
	}
	content := map[string]string{}
	for _, lang := range Langs {
		c, err := b.guides(lang)
		if err != nil {
			return nil, err
		}
		content[lang] = c
	}
	for id := range b.commands {
		if !b.emitted[id] {
			return nil, fmt.Errorf("example %s is not shown anywhere on the page", id)
		}
	}
	var buf bytes.Buffer
	t := template.Must(template.New("page").Parse(pageTmpl))
	data := map[string]any{
		"CSS": template.CSS(pageCSS), "JS": template.JS(pageJS), // #nosec G203 -- our own embedded assets
		"UZ": template.HTML(content["uz"]), "EN": template.HTML(content["en"]), // #nosec G203 -- escaped by docsmd/docsgen
		"Nav": b.navHTML(), "TryIt": b.tryItHTML(),
	}
	if err := t.Execute(&buf, data); err != nil {
		return nil, err
	}
	out := buf.Bytes()
	if err := CheckSafe(out); err != nil {
		return nil, err
	}
	return out, nil
}

func (b *builder) loadSpec(api, file string) error {
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromFile(filepath.Join(b.root, file))
	if err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	if err := doc.Validate(loader.Context); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	tagOrder := map[string]int{}
	for i, t := range doc.Tags {
		tagOrder[t.Name] = i
	}
	var ops []Operation
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			id := api + "." + op.OperationID
			ex, ok := b.ex.Examples[id]
			if !ok {
				return fmt.Errorf("%s: operation %s has no example in %s", file, id, ExamplesFile)
			}
			ex.ID = id
			cmd, err := ex.Command(strings.ToUpper(method), path)
			if err != nil {
				return err
			}
			if op.Responses.Status(ex.Expect) == nil {
				return fmt.Errorf("%s: expect %d is not a documented response", id, ex.Expect)
			}
			tag := ""
			if len(op.Tags) > 0 {
				tag = op.Tags[0]
			}
			o := Operation{API: api, ID: op.OperationID, Method: strings.ToUpper(method), Path: path, Tag: tag, Op: op, Example: ex, Command: cmd}
			ops = append(ops, o)
			b.all[id], b.commands[id] = ex, cmd
		}
	}
	sort.SliceStable(ops, func(i, j int) bool {
		if ti, tj := tagOrder[ops[i].Tag], tagOrder[ops[j].Tag]; ti != tj {
			return ti < tj
		}
		return ops[i].Example.Order < ops[j].Example.Order
	})
	b.ops[api] = ops
	return nil
}

var directiveRe = regexp.MustCompile(`(?m)^@@([a-z-]+)@@\s*$`)

// guides renders docs-site/guides/<lang>/*.md in file order, with directives.
func (b *builder) guides(lang string) (string, error) {
	files, err := filepath.Glob(filepath.Join(b.root, GuidesDir, lang, "*.md"))
	if err != nil || len(files) == 0 {
		return "", fmt.Errorf("no guides for %s", lang)
	}
	sort.Strings(files)
	var out strings.Builder
	for _, f := range files {
		src, err := os.ReadFile(f) // #nosec G304 -- repository file
		if err != nil {
			return "", err
		}
		text := string(src)
		locs := directiveRe.FindAllStringSubmatchIndex(text, -1)
		pos := 0
		for _, l := range append(locs, []int{len(text), len(text), len(text), len(text)}) {
			chunk := text[pos:l[0]]
			if strings.TrimSpace(chunk) != "" {
				h, err := b.markdown(lang, chunk)
				if err != nil {
					return "", fmt.Errorf("%s: %w", f, err)
				}
				out.WriteString(h)
			}
			if l[2] < l[3] {
				h, err := b.directive(lang, text[l[2]:l[3]])
				if err != nil {
					return "", fmt.Errorf("%s: %w", f, err)
				}
				out.WriteString(h)
			}
			pos = l[1]
		}
	}
	return out.String(), nil
}

func (b *builder) markdown(lang, src string) (string, error) {
	// Code blocks are rendered by b.code (with their own placeholder spans and run data); they are
	// kept out of the placeholder pass over the prose so attributes are never touched.
	var blocks []string
	h, heads, err := docsmd.Render(src, docsmd.Options{IDPrefix: lang + "-", Code: func(cl, info, body string) (string, bool) {
		blocks = append(blocks, b.code(cl, info, body))
		return fmt.Sprintf("\x00block%d\x00", len(blocks)-1), true
	}})
	if err != nil {
		return "", err
	}
	h = placeholderSpans(h, b.ex.Placeholders)
	for i, blk := range blocks {
		h = strings.Replace(h, fmt.Sprintf("\x00block%d\x00", i), blk, 1)
	}
	for _, hd := range heads {
		if b.ids[hd.ID] {
			return "", fmt.Errorf("duplicate heading id %s", hd.ID)
		}
		b.ids[hd.ID] = true
		if hd.Level <= 2 {
			b.nav = append(b.nav, navItem{Level: hd.Level, ID: hd.ID, Text: hd.Text, Lang: lang})
		}
	}
	return h, nil
}

var refRe = regexp.MustCompile(`^ref=([a-z]+\.[A-Za-z0-9]+)$`)

// code renders fenced code: ```curl ref=<example id>``` shows a runnable example; anything else is
// an escaped block with a copy button.
func (b *builder) code(lang, info, body string) string {
	if lang == "curl" {
		if m := refRe.FindStringSubmatch(info); m != nil {
			if cmd, ok := b.commands[m[1]]; ok {
				run := !b.emitted[m[1]]
				b.emitted[m[1]] = true
				return curlBlock(b.all[m[1]], cmd, b.ex.Placeholders, run)
			}
		}
		return `<p class="error">unknown example ` + html.EscapeString(info) + `</p>`
	}
	return `<div class="code"><div class="code-bar"><span class="code-lang">` + html.EscapeString(lang) +
		`</span><button type="button" class="copy" aria-label="Copy">⧉</button></div><pre><code>` +
		codeHTML(body, b.ex.Placeholders) + `</code></pre></div>`
}

func (b *builder) directive(lang, name string) (string, error) {
	switch name {
	case "reference":
		return b.reference(lang), nil
	case "differences":
		return b.differences(lang)
	case "lifecycle":
		return lifecycleSVG, nil
	}
	return "", fmt.Errorf("unknown directive @@%s@@", name)
}

var groupTitles = map[string][2]string{
	"native/videos": {"Videolar", "Videos"}, "native/uploads": {"Yuklash (tus)", "Uploads (tus)"},
	"native/playback": {"Ijro", "Playback"}, "native/tracks": {"Audio va subtitrlar", "Audio and subtitles"},
	"native/webhooks": {"Webhooklar", "Webhooks"},
	"compat/projects": {"Loyihalar", "Projects"}, "compat/folders": {"Papkalar", "Folders"}, "compat/videos": {"Videolar", "Videos"},
	"compat/subtitles": {"Subtitrlar", "Subtitles"}, "compat/posters": {"Posterlar", "Posters"},
	"compat/privacy-domains": {"Ruxsat etilgan domenlar", "Privacy domains"}, "compat/webhooks": {"Webhooklar", "Webhooks"},
	"compat/upload": {"Yuklash", "Upload"}, "compat/player": {"Pleyer hosti", "Player host"},
}

// reference renders both APIs, grouped by tag. Runnable data is written once (uz copy).
func (b *builder) reference(lang string) string {
	var out strings.Builder
	for _, api := range []string{"native", "compat"} {
		title := map[string][2]string{"native": {"Asosiy API (/v1)", "Native API (/v1)"},
			"compat": {"Kinescope bilan mos API", "Kinescope-compatible API"}}[api]
		hid := lang + "-ref-" + api
		t := title[0]
		if lang == "en" {
			t = title[1]
		}
		fmt.Fprintf(&out, `<h3 id="%s">%s</h3>`, hid, html.EscapeString(t))
		b.nav = append(b.nav, navItem{Level: 2, ID: hid, Text: t, Lang: lang})
		tag := ""
		for _, o := range b.ops[api] {
			if o.Tag != tag {
				tag = o.Tag
				g := groupTitles[api+"/"+tag]
				gt := g[0]
				if lang == "en" {
					gt = g[1]
				}
				fmt.Fprintf(&out, `<h4 class="group">%s</h4>`, html.EscapeString(gt))
			}
			run := !b.emitted[o.API+"."+o.ID]
			b.emitted[o.API+"."+o.ID] = true
			op := o
			if lang == "en" {
				op.Example.UZ = ""
			}
			s := renderOperation(op, b.ex.Placeholders, run)
			anchor := o.Anchor()
			if lang != "uz" { // endpoint anchors exist once: the default language keeps the short id
				anchor = lang + "-" + o.Anchor()
				s = strings.Replace(s, `id="`+o.Anchor()+`"`, `id="`+anchor+`"`, 1)
				s = strings.Replace(s, `href="#`+o.Anchor()+`"`, `href="#`+anchor+`"`, 1)
			}
			b.nav = append(b.nav, navItem{Level: 3, ID: anchor, Text: o.Method + " " + o.Path, Lang: lang})
			out.WriteString(s)
		}
	}
	return out.String()
}

// differences renders the table of contract.md §15.
func (b *builder) differences(lang string) (string, error) {
	src, err := os.ReadFile(filepath.Join(b.root, ContractFile)) // #nosec G304 -- repository file
	if err != nil {
		return "", err
	}
	text := string(src)
	start := strings.Index(text, "## 15. Deliberate differences from Kinescope")
	if start < 0 {
		return "", fmt.Errorf("%s: section 15 not found", ContractFile)
	}
	rest := text[start:]
	end := strings.Index(rest[3:], "\n## ")
	if end > 0 {
		rest = rest[:end+3]
	}
	var lines []string
	for _, l := range strings.Split(rest, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "|") {
			lines = append(lines, l)
		}
	}
	if len(lines) < 3 {
		return "", fmt.Errorf("%s: differences table not found", ContractFile)
	}
	h, _, err := docsmd.Render(strings.Join(lines, "\n"), docsmd.Options{IDPrefix: lang + "-diff-"})
	return h, err
}

func (b *builder) navHTML() template.HTML {
	var s strings.Builder
	for _, n := range b.nav {
		fmt.Fprintf(&s, `<li class="lvl%d l-%s"><a href="#%s">%s</a></li>`, n.Level, n.Lang, html.EscapeString(n.ID), html.EscapeString(n.Text))
	}
	return template.HTML(s.String()) // #nosec G203 -- escaped above
}

func (b *builder) tryItHTML() template.HTML {
	var s strings.Builder
	for _, v := range b.ex.TryIt {
		fmt.Fprintf(&s, `<label>%s <input type="text" data-tryit="%s" placeholder="%s" autocomplete="off" spellcheck="false"></label>`,
			v, v, html.EscapeString(b.ex.Placeholders[v]))
	}
	return template.HTML(s.String()) // #nosec G203 -- escaped above
}
