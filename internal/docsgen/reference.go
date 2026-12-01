package docsgen

import (
	"encoding/json"
	"fmt"
	"html"
	"sort"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

// Operation is one documented endpoint.
type Operation struct {
	API     string // "native" or "compat"
	ID      string // operationId
	Method  string
	Path    string
	Tag     string
	Op      *openapi3.Operation
	Example Example
	Command string
}

// Anchor is the stable id of an endpoint in the page.
func (o Operation) Anchor() string { return "op-" + o.API + "-" + o.ID }

func typeName(s *openapi3.Schema) string {
	if s == nil {
		return ""
	}
	t := strings.Join(s.Type.Slice(), "|")
	switch {
	case t == "array" && s.Items != nil && s.Items.Value != nil:
		return typeName(s.Items.Value) + "[]"
	case t == "" && len(s.AllOf) == 1 && s.AllOf[0].Value != nil:
		t = typeName(s.AllOf[0].Value)
	}
	if s.Format != "" && s.Format != "binary" {
		t += " (" + s.Format + ")"
	}
	if s.Format == "binary" {
		t = "file"
	}
	if s.Nullable {
		t += " | null"
	}
	if len(s.Enum) > 0 && len(s.Enum) <= 12 {
		var vs []string
		for _, v := range s.Enum {
			vs = append(vs, fmt.Sprint(v))
		}
		t += ": " + strings.Join(vs, ", ")
	}
	return t
}

// exampleValue synthesises a deterministic example from a schema (response examples).
func exampleValue(name string, s *openapi3.Schema, depth int) any {
	if s == nil || depth > 6 {
		return nil
	}
	if s.Example != nil {
		return s.Example
	}
	if len(s.AllOf) == 1 && s.AllOf[0].Value != nil {
		return exampleValue(name, s.AllOf[0].Value, depth)
	}
	if len(s.Enum) > 0 {
		return s.Enum[0]
	}
	switch {
	case s.Type.Is("object"):
		out := map[string]any{}
		for k, p := range s.Properties {
			out[k] = exampleValue(k, p.Value, depth+1)
		}
		return out
	case s.Type.Is("array"):
		if s.Items == nil || s.Items.Value == nil || depth > 4 {
			return []any{}
		}
		return []any{exampleValue(name, s.Items.Value, depth+1)}
	case s.Type.Is("integer"):
		switch {
		case strings.Contains(name, "size") || strings.Contains(name, "bytes"):
			return 10485760
		case name == "width":
			return 1280
		case name == "height":
			return 720
		case strings.Contains(name, "bitrate"):
			return 2800000
		case name == "page" || name == "per_page" || name == "limit":
			return 10
		}
		return 1
	case s.Type.Is("number"):
		if strings.Contains(name, "duration") {
			return 600.5
		}
		return 1.5
	case s.Type.Is("boolean"):
		return false
	case s.Type.Is("string"):
		switch {
		case s.Format == "uuid" || name == "id" || strings.HasSuffix(name, "_id"):
			return "3f2b6c1e-8a4d-4f0b-9c7e-2d5a1b6e9f30"
		case s.Format == "date-time" || strings.HasSuffix(name, "_at"):
			return "2026-12-01T10:00:00Z"
		case strings.Contains(name, "url") || strings.Contains(name, "link") || name == "endpoint" || name == "original" ||
			name == "md" || name == "sm" || name == "xs":
			return "https://media.example.com/…"
		case name == "title" || name == "name":
			return "Lesson 1"
		case name == "language":
			return "uz"
		case name == "secret":
			return "whsec_…"
		case name == "token":
			return "…"
		case name == "password":
			return "<REDACTED>"
		}
		return "…"
	}
	return nil
}

func bi(uz, en string) string {
	return `<span class="l-uz">` + html.EscapeString(uz) + `</span><span class="l-en">` + html.EscapeString(en) + `</span>`
}

// renderOperation is the reference entry of one endpoint.
func renderOperation(o Operation, ph map[string]string, run bool) string {
	var b strings.Builder
	op := o.Op
	fmt.Fprintf(&b, `<article class="endpoint" id="%s">`, o.Anchor())
	fmt.Fprintf(&b, `<h4><a class="anchor" href="#%s" aria-label="link">#</a><span class="method m-%s">%s</span> <code class="path">%s</code></h4>`,
		o.Anchor(), strings.ToLower(o.Method), o.Method, html.EscapeString(o.Path))
	uz := o.Example.UZ
	if uz == "" {
		uz = op.Summary
	}
	fmt.Fprintf(&b, `<p class="summary">%s</p>`, bi(uz, op.Summary))
	if op.Description != "" {
		fmt.Fprintf(&b, `<p class="desc">%s</p>`, inlineDesc(op.Description))
	}
	auth := "API key"
	if o.API == "compat" {
		auth = "UUID token"
	}
	public := op.Security != nil && len(*op.Security) == 0
	if public {
		fmt.Fprintf(&b, `<p class="auth">%s</p>`, bi("Avtorizatsiya talab qilinmaydi (havolaning o'zi ruxsatnoma).", "No Authorization header (the link itself is the permission)."))
	} else {
		fmt.Fprintf(&b, `<p class="auth">%s <code>Authorization: Bearer …</code> (%s)</p>`, bi("Sarlavha:", "Header:"), auth)
	}
	// parameters
	var rows []string
	for _, pr := range op.Parameters {
		if pr.Value == nil {
			continue
		}
		p := pr.Value
		var st *openapi3.Schema
		if p.Schema != nil {
			st = p.Schema.Value
		}
		rows = append(rows, fmt.Sprintf("<tr><td><code>%s</code></td><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>",
			html.EscapeString(p.Name), p.In, html.EscapeString(typeName(st)), yes(p.Required), inlineDesc(p.Description)))
	}
	if len(rows) > 0 {
		fmt.Fprintf(&b, `<h5>%s</h5><div class="table-wrap"><table><thead><tr><th>%s</th><th>%s</th><th>%s</th><th>%s</th><th>%s</th></tr></thead><tbody>%s</tbody></table></div>`,
			bi("Parametrlar", "Parameters"), bi("Nomi", "Name"), bi("Joyi", "In"), bi("Turi", "Type"), bi("Majburiy", "Required"),
			bi("Tavsif", "Description"), strings.Join(rows, ""))
	}
	// request body
	if op.RequestBody != nil && op.RequestBody.Value != nil {
		for _, ct := range sortedKeys(op.RequestBody.Value.Content) {
			mt := op.RequestBody.Value.Content[ct]
			fmt.Fprintf(&b, `<h5>%s <code>%s</code></h5>`, bi("So'rov tanasi", "Request body"), html.EscapeString(ct))
			if mt.Schema == nil || mt.Schema.Value == nil {
				continue
			}
			s := mt.Schema.Value
			if len(s.Properties) == 0 {
				fmt.Fprintf(&b, `<p>%s</p>`, html.EscapeString(typeName(s)))
				continue
			}
			req := map[string]bool{}
			for _, r := range s.Required {
				req[r] = true
			}
			var fr []string
			for _, name := range sortedKeys(s.Properties) {
				pv := s.Properties[name].Value
				desc := ""
				if pv != nil {
					desc = pv.Description
				}
				fr = append(fr, fmt.Sprintf("<tr><td><code>%s</code></td><td>%s</td><td>%s</td><td>%s</td></tr>",
					html.EscapeString(name), html.EscapeString(typeName(pv)), yes(req[name]), inlineDesc(desc)))
			}
			fmt.Fprintf(&b, `<div class="table-wrap"><table><thead><tr><th>%s</th><th>%s</th><th>%s</th><th>%s</th></tr></thead><tbody>%s</tbody></table></div>`,
				bi("Maydon", "Field"), bi("Turi", "Type"), bi("Majburiy", "Required"), bi("Tavsif", "Description"), strings.Join(fr, ""))
		}
	}
	// example request
	fmt.Fprintf(&b, `<h5>%s</h5>`, bi("Misol", "Example"))
	b.WriteString(curlBlock(o.Example, o.Command, ph, run))
	// responses
	var codes []string
	for code := range op.Responses.Map() {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	fmt.Fprintf(&b, `<h5>%s</h5><ul class="responses">`, bi("Javoblar", "Responses"))
	for _, code := range codes {
		r := op.Responses.Map()[code].Value
		desc := ""
		if r != nil && r.Description != nil {
			desc = *r.Description
		}
		cls := "ok"
		if code >= "400" {
			cls = "err"
		}
		fmt.Fprintf(&b, `<li><span class="status s-%s">%s</span> %s</li>`, cls, code, inlineDesc(desc))
	}
	b.WriteString("</ul>")
	if r := op.Responses.Status(o.Example.Expect); r != nil && r.Value != nil {
		for ct, mt := range r.Value.Content {
			if !strings.Contains(ct, "json") || mt.Schema == nil || mt.Schema.Value == nil {
				continue
			}
			ex, _ := json.MarshalIndent(exampleValue("", mt.Schema.Value, 0), "", "  ")
			fmt.Fprintf(&b, `<h5>%s %d</h5><div class="code"><div class="code-bar"><span class="code-lang">json</span><button type="button" class="copy" aria-label="Copy">⧉</button></div><pre><code>%s</code></pre></div>`,
				bi("Javob namunasi", "Example response"), o.Example.Expect, html.EscapeString(string(ex)))
		}
	}
	b.WriteString("</article>\n")
	return b.String()
}

func yes(b bool) string {
	if b {
		return bi("ha", "yes")
	}
	return ""
}

// inlineDesc renders a spec description (plain text with `code`), escaped.
func inlineDesc(s string) string {
	s = strings.TrimSpace(s)
	out := html.EscapeString(s)
	parts := strings.Split(out, "`")
	if len(parts)%2 == 0 { // unbalanced backticks: leave as text
		return out
	}
	for i := 1; i < len(parts); i += 2 {
		parts[i] = "<code>" + parts[i] + "</code>"
	}
	return strings.Join(parts, "")
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
