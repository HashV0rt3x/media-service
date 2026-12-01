package docsgen

import (
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"sort"
	"strings"
)

// Example is one runnable request (docs-site/examples.yaml).
type Example struct {
	ID      string            `yaml:"-"`
	UZ      string            `yaml:"uz"`
	Order   int               `yaml:"order"`
	Method  string            `yaml:"method"` // snippets only; operations take it from the spec
	Path    string            `yaml:"path"`   // snippets only
	Host    string            `yaml:"host"`
	Auth    string            `yaml:"auth"`
	URL     string            `yaml:"url"`
	Params  map[string]string `yaml:"params"`
	Query   string            `yaml:"query"`
	Headers map[string]string `yaml:"headers"`
	JSON    any               `yaml:"json"`
	Raw     string            `yaml:"raw"`
	Form    map[string]string `yaml:"form"`
	File    string            `yaml:"file"`
	Head    bool              `yaml:"head"`
	Expect  int               `yaml:"expect"`
	Capture map[string]string `yaml:"capture"`
	Wait    *Wait             `yaml:"wait"`
}

// Wait repeats a request until a JSON field has one of the values (processing).
type Wait struct {
	Path    string   `yaml:"path" json:"path"`
	Until   []string `yaml:"until" json:"until"`
	Seconds int      `yaml:"seconds" json:"seconds"`
}

// ExampleFile is docs-site/examples.yaml.
type ExampleFile struct {
	Placeholders map[string]string  `yaml:"placeholders"`
	TryIt        []string           `yaml:"tryit"`
	Files        map[string]string  `yaml:"files"`
	Examples     map[string]Example `yaml:"examples"`
	Snippets     map[string]Example `yaml:"snippets"`
}

var varRe = regexp.MustCompile(`\{\{([A-Z][A-Z0-9_]*)\}\}`)

func (e Example) defaults() (host, auth string) {
	if strings.HasPrefix(e.ID, "compat.") {
		return "COMPAT_API", "COMPAT_TOKEN"
	}
	return "BASE_URL", "API_KEY"
}

// Command builds the curl command template ({{VAR}} placeholders) for method and path.
func (e Example) Command(method, path string) (string, error) {
	host, auth := e.defaults()
	if e.Host != "" {
		host = e.Host
	}
	if e.Auth != "" {
		auth = e.Auth
	}
	u := e.URL
	if u == "" {
		p := path
		for name, v := range e.Params {
			if !strings.Contains(p, "{"+name+"}") {
				return "", fmt.Errorf("%s: path %s has no {%s}", e.ID, path, name)
			}
			if strings.Contains(v, ".") { // a literal value (e.g. md.jpg)
				p = strings.ReplaceAll(p, "{"+name+"}", v)
			} else {
				p = strings.ReplaceAll(p, "{"+name+"}", "{{"+v+"}}")
			}
		}
		if m := regexp.MustCompile(`\{[a-z_]+\}`).FindString(p); m != "" {
			return "", fmt.Errorf("%s: path parameter %s has no value", e.ID, m)
		}
		u = "{{" + host + "}}" + p
		if e.Query != "" {
			u += "?" + e.Query
		}
	}
	var parts []string
	first := "curl"
	if strings.ContainsAny(u, "[]") {
		first += " -g" // no URL globbing for status[]=…
	}
	switch {
	case e.Head:
		first += " -I"
	case method != "GET":
		first += " -X " + method
	}
	parts = append(parts, first+` "`+u+`"`)
	if auth != "none" {
		parts = append(parts, `-H "Authorization: Bearer {{`+auth+`}}"`)
	}
	keys := make([]string, 0, len(e.Headers))
	for k := range e.Headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	hasCT := false
	for _, k := range keys {
		hasCT = hasCT || strings.EqualFold(k, "Content-Type")
		parts = append(parts, `-H "`+k+": "+e.Headers[k]+`"`)
	}
	switch {
	case e.JSON != nil:
		b, err := json.Marshal(e.JSON)
		if err != nil {
			return "", fmt.Errorf("%s: %w", e.ID, err)
		}
		if strings.Contains(string(b), "'") {
			return "", fmt.Errorf("%s: JSON bodies must not contain single quotes", e.ID)
		}
		if !hasCT {
			parts = append(parts, `-H "Content-Type: application/json"`)
		}
		parts = append(parts, "-d '"+string(b)+"'")
	case e.Raw != "":
		if !hasCT {
			parts = append(parts, `-H "Content-Type: application/json"`)
		}
		parts = append(parts, "-d "+e.Raw)
	case len(e.Form) > 0:
		fk := make([]string, 0, len(e.Form))
		for k := range e.Form {
			fk = append(fk, k)
		}
		sort.Strings(fk)
		for _, k := range fk {
			parts = append(parts, `-F "`+k+"="+e.Form[k]+`"`)
		}
	case e.File != "":
		parts = append(parts, "--data-binary @"+e.File)
	}
	return strings.Join(parts, " \\\n  "), nil
}

// codeHTML renders a command for the page: escaped, with each {{VAR}} as a span the "Try it"
// bar can fill (only placeholders are written into the file).
func codeHTML(cmd string, placeholders map[string]string) string {
	return placeholderSpans(html.EscapeString(cmd), placeholders)
}

// placeholderSpans turns {{VAR}} in already escaped HTML into "Try it" spans.
func placeholderSpans(escaped string, placeholders map[string]string) string {
	return varRe.ReplaceAllStringFunc(escaped, func(m string) string {
		name := varRe.FindStringSubmatch(m)[1]
		ph, ok := placeholders[name]
		if !ok {
			ph = name
		}
		return `<span class="var" data-var="` + name + `">` + html.EscapeString(ph) + `</span>`
	})
}

// runMeta is what tools/docsrun needs to run a block (data-run attribute).
type runMeta struct {
	ID      string            `json:"id"`
	Order   int               `json:"order"`
	Expect  int               `json:"expect"`
	Capture map[string]string `json:"capture,omitempty"`
	Wait    *Wait             `json:"wait,omitempty"`
}

// curlBlock is the HTML of a runnable example. run=false renders it without run data (the same
// example shown a second time, e.g. in the other language).
func curlBlock(e Example, cmd string, placeholders map[string]string, run bool) string {
	var b strings.Builder
	b.WriteString(`<div class="code"><div class="code-bar"><span class="code-lang">curl</span>`)
	fmt.Fprintf(&b, `<span class="expect" title="HTTP">→ %d</span>`, e.Expect)
	b.WriteString(`<button type="button" class="copy" aria-label="Copy">⧉</button></div><pre`)
	if run {
		meta, _ := json.Marshal(runMeta{ID: e.ID, Order: e.Order, Expect: e.Expect, Capture: e.Capture, Wait: e.Wait})
		fmt.Fprintf(&b, ` data-run="%s" data-cmd="%s"`, html.EscapeString(string(meta)), html.EscapeString(cmd))
	}
	fmt.Fprintf(&b, `><code>%s</code></pre></div>`, codeHTML(cmd, placeholders))
	return b.String()
}
