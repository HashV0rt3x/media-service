// Package contracttest checks Kinescope-compatible responses against the hand-written OpenAPI
// contract in docs/kinescope-compat/kinescope-compat.yaml.
//
// It is a test helper: only _test.go files may import it (kin-openapi is a test-only dependency,
// see TestNotLinkedIntoCommands). Response schemas in the YAML are strict, so a handler that adds,
// drops or retypes a field fails its contract test.
package contracttest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
)

// Contract files, relative to the repository root.
const (
	SpecPath       = "docs/kinescope-compat/kinescope-compat.yaml" // Kinescope-compatible API
	NativeSpecPath = "docs/api/openapi.yaml"                       // native /v1 API
)

// Spec is a loaded, validated contract.
type Spec struct {
	Doc *openapi3.T
	ops map[string]route
}

type route struct {
	path   string
	method string
	item   *openapi3.PathItem
	op     *openapi3.Operation
}

// OutOfScope is one entry of the top-level `x-out-of-scope` list: a Kinescope endpoint we answer
// with 501 / error.code 501501.
type OutOfScope struct {
	Host    string `json:"host"`
	Method  string `json:"method"`
	Path    string `json:"path"`
	Feature string `json:"feature"`
}

var (
	cacheMu sync.Mutex
	cache   = map[string]*Spec{}
)

// LoadSpec returns the contract at rel (relative to the repository root), loading and
// validating it once per test binary.
func LoadSpec(rel string) (*Spec, error) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if s, ok := cache[rel]; ok {
		return s, nil
	}
	s, err := loadFile(filepath.Join(RepoRoot(), filepath.FromSlash(rel)))
	if err != nil {
		return nil, err
	}
	cache[rel] = s
	return s, nil
}

// Load returns the Kinescope-compatible contract.
func Load() (*Spec, error) { return LoadSpec(SpecPath) }

type fataler interface {
	Helper()
	Fatalf(string, ...any)
}

// MustLoad is Load for tests.
func MustLoad(t fataler) *Spec { return mustLoad(t, SpecPath) }

// MustLoadNative loads the native API contract for tests.
func MustLoadNative(t fataler) *Spec { return mustLoad(t, NativeSpecPath) }

func mustLoad(t fataler, rel string) *Spec {
	t.Helper()
	s, err := LoadSpec(rel)
	if err != nil {
		t.Fatalf("load contract %s: %v", rel, err)
	}
	return s
}

// RepoRoot is the repository root (from this file's location).
func RepoRoot() string {
	_, self, _, _ := runtime.Caller(0)
	// internal/kinescopecompat/contracttest/contracttest.go → repository root
	return filepath.Join(filepath.Dir(self), "..", "..", "..")
}

func loadFile(path string) (*Spec, error) {
	data, err := os.ReadFile(path) //nolint:gosec // fixed path inside the repository
	if err != nil {
		return nil, fmt.Errorf("read contract: %w", err)
	}
	return parse(data)
}

func parse(data []byte) (*Spec, error) {
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromData(data)
	if err != nil {
		return nil, fmt.Errorf("parse contract: %w", err)
	}
	if err := doc.Validate(context.Background()); err != nil {
		return nil, fmt.Errorf("invalid contract: %w", err)
	}
	s := &Spec{Doc: doc, ops: map[string]route{}}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			if op.OperationID == "" {
				return nil, fmt.Errorf("%s %s: missing operationId", method, path)
			}
			if _, dup := s.ops[op.OperationID]; dup {
				return nil, fmt.Errorf("duplicate operationId %q", op.OperationID)
			}
			s.ops[op.OperationID] = route{path: path, method: method, item: item, op: op}
		}
	}
	return s, nil
}

// OperationIDs returns every operationId in the contract, sorted.
func (s *Spec) OperationIDs() []string {
	ids := make([]string, 0, len(s.ops))
	for id := range s.ops {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// Operation returns the path template and method of an operation.
func (s *Spec) Operation(opID string) (path, method string, op *openapi3.Operation, ok bool) {
	r, ok := s.ops[opID]
	if !ok {
		return "", "", nil, false
	}
	return r.path, r.method, r.op, true
}

// OutOfScope returns the `x-out-of-scope` list.
func (s *Spec) OutOfScope() ([]OutOfScope, error) {
	raw, ok := s.Doc.Extensions["x-out-of-scope"]
	if !ok {
		return nil, errors.New("contract has no x-out-of-scope list")
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("x-out-of-scope: want a list, got %T", raw)
	}
	out := make([]OutOfScope, 0, len(items))
	for i, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("x-out-of-scope[%d]: want an object, got %T", i, it)
		}
		e := OutOfScope{}
		e.Host, _ = m["host"].(string)
		e.Method, _ = m["method"].(string)
		e.Path, _ = m["path"].(string)
		e.Feature, _ = m["feature"].(string)
		out = append(out, e)
	}
	return out, nil
}

// Response is what a contract test observed for one call.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// FromHTTP reads an *http.Response (and closes its body).
func FromHTTP(res *http.Response) (Response, error) {
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return Response{}, fmt.Errorf("read body: %w", err)
	}
	return Response{Status: res.StatusCode, Header: res.Header.Clone(), Body: body}, nil
}

// ValidateResponse checks status, headers, content type and (for JSON) body of a response to
// operation opID. pathParams are the concrete values of the path template. The status code must
// be one the contract lists for the operation.
func (s *Spec) ValidateResponse(ctx context.Context, opID string, req *http.Request, pathParams map[string]string, res Response) error {
	r, ok := s.ops[opID]
	if !ok {
		return fmt.Errorf("unknown operationId %q", opID)
	}
	if !strings.EqualFold(req.Method, r.method) {
		return fmt.Errorf("%s: request method %s, contract says %s", opID, req.Method, r.method)
	}
	if res.Status == http.StatusNoContent && len(res.Body) > 0 {
		return fmt.Errorf("%s: 204 with a body", opID)
	}

	opts := &openapi3filter.Options{IncludeResponseStatus: true, MultiError: true}
	if ct := res.Header.Get("Content-Type"); len(res.Body) > 0 && !isJSON(ct) {
		// HTML pages, scripts, images and playlists: check that the content type is one the
		// contract lists, then skip the body (there is no schema to check it against).
		if err := s.checkDocumentedContentType(r.op, res.Status, ct); err != nil {
			return fmt.Errorf("%s: %w", opID, err)
		}
		opts.ExcludeResponseBody = true
	}

	input := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{
			Request:    req,
			PathParams: pathParams,
			Route: &routers.Route{
				Spec: s.Doc, Path: r.path, PathItem: r.item, Method: r.method, Operation: r.op,
			},
		},
		Status:  res.Status,
		Header:  res.Header,
		Options: opts,
	}
	input.SetBodyBytes(res.Body)
	if err := openapi3filter.ValidateResponse(ctx, input); err != nil {
		return fmt.Errorf("%s %d: %w\nbody: %s", opID, res.Status, err, truncate(res.Body, 2000))
	}
	return nil
}

func (s *Spec) checkDocumentedContentType(op *openapi3.Operation, status int, ct string) error {
	ref := op.Responses.Status(status)
	if ref == nil || ref.Value == nil {
		return fmt.Errorf("status %d is not in the contract", status)
	}
	if len(ref.Value.Content) == 0 {
		return fmt.Errorf("status %d: contract lists no body, got %q", status, ct)
	}
	if ref.Value.Content.Get(ct) == nil {
		return fmt.Errorf("status %d: content type %q is not in the contract", status, ct)
	}
	return nil
}

// ValidateSchema checks a JSON document against a named component schema, e.g. the webhook
// payload "MediaUpdateStatusEvent".
func (s *Spec) ValidateSchema(name string, doc []byte) error {
	ref, ok := s.Doc.Components.Schemas[name]
	if !ok {
		return fmt.Errorf("unknown schema %q", name)
	}
	value, err := decodeJSON(doc)
	if err != nil {
		return err
	}
	if err := ref.Value.VisitJSON(value, openapi3.MultiErrors(), openapi3.VisitAsResponse()); err != nil {
		return fmt.Errorf("schema %s: %w", name, err)
	}
	return nil
}

// Missing returns the operations of the contract that are not in covered, and the entries of
// covered that are not operations of the contract. Both are sorted.
func (s *Spec) Missing(covered []string) (uncovered, unknown []string) {
	have := map[string]bool{}
	for _, id := range covered {
		have[id] = true
		if _, ok := s.ops[id]; !ok {
			unknown = append(unknown, id)
		}
	}
	for _, id := range s.OperationIDs() {
		if !have[id] {
			uncovered = append(uncovered, id)
		}
	}
	slices.Sort(unknown)
	return uncovered, unknown
}

func isJSON(ct string) bool {
	mt, _, err := mime.ParseMediaType(ct)
	return err == nil && (mt == "application/json" || strings.HasSuffix(mt, "+json"))
}

func decodeJSON(doc []byte) (any, error) {
	var v any
	if err := json.Unmarshal(doc, &v); err != nil {
		return nil, fmt.Errorf("decode JSON: %w", err)
	}
	return v, nil
}

func truncate(b []byte, n int) []byte {
	if len(b) <= n {
		return b
	}
	return append(bytes.Clone(b[:n]), "…"...)
}
