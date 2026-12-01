package contracttest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const (
	vid  = "0b9f6e0e-8c1a-4d55-9e1d-2a7c3f6b8d10"
	pid  = "5a1d2c3b-4e5f-4a6b-8c7d-9e0f1a2b3c4d"
	ts   = "2026-12-01T10:00:00.123456Z"
	docs = "https://docs.kinescope.com/"
)

func TestContractLoadsAndIsValid(t *testing.T) {
	s := MustLoad(t)
	if n := len(s.OperationIDs()); n < 40 {
		t.Fatalf("contract has %d operations, expected the full VOD core (≥ 40)", n)
	}
}

// Every operation must say where it comes from (contract rule: each endpoint with its source URL).
func TestEveryOperationHasSource(t *testing.T) {
	s := MustLoad(t)
	for _, id := range s.OperationIDs() {
		_, _, op, _ := s.Operation(id)
		src, _ := op.Extensions["x-source"].(string)
		if !strings.HasPrefix(src, docs) {
			t.Errorf("%s: x-source %q does not point at %s", id, src, docs)
		}
		if _, ok := op.Extensions["x-contract"].(string); !ok {
			t.Errorf("%s: missing x-contract (section of contract.md)", id)
		}
	}
}

// Authenticated operations must document 401, and every JSON error response must use the
// Kinescope error envelope.
func TestAuthenticatedOperationsDocumentErrors(t *testing.T) {
	s := MustLoad(t)
	for _, id := range s.OperationIDs() {
		_, _, op, _ := s.Operation(id)
		public := op.Security != nil && len(*op.Security) == 0
		if !public && op.Responses.Status(http.StatusUnauthorized) == nil {
			t.Errorf("%s: authenticated operation without a 401 response", id)
		}
		for code, ref := range op.Responses.Map() {
			if code[0] < '4' || ref.Value == nil {
				continue
			}
			mt := ref.Value.Content.Get("application/json")
			if mt == nil {
				continue
			}
			if got := mt.Schema.Ref; got != "#/components/schemas/ErrorEnvelope" {
				t.Errorf("%s %s: error schema %q, want ErrorEnvelope", id, code, got)
			}
		}
	}
}

func TestOutOfScopeList(t *testing.T) {
	s := MustLoad(t)
	list, err := s.OutOfScope()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 10 {
		t.Fatalf("x-out-of-scope has %d entries", len(list))
	}
	for i, e := range list {
		if e.Host != "api" && e.Host != "uploader" {
			t.Errorf("[%d] host %q", i, e.Host)
		}
		if !slices.Contains([]string{"GET", "POST", "PUT", "PATCH", "DELETE"}, e.Method) {
			t.Errorf("[%d] method %q", i, e.Method)
		}
		if !strings.HasPrefix(e.Path, "/") || e.Feature == "" {
			t.Errorf("[%d] path %q feature %q", i, e.Path, e.Feature)
		}
	}
}

func video() map[string]any {
	return map[string]any{
		"id": vid, "project_id": pid, "folder_id": nil, "version": 0,
		"title": "Dars 1", "subtitle": "", "description": "", "status": "done", "progress": 100,
		"duration": 66.5, "has_audio": true,
		"assets": []any{map[string]any{
			"id": "1b9f6e0e-8c1a-4d55-9e1d-2a7c3f6b8d10", "video_id": vid, "original_name": "720p",
			"file_size": 1024, "filetype": "mp4", "quality": "720p", "resolution": "1280x720",
			"url": "", "download_link": "", "created_at": ts, "updated_at": nil, "deleted_at": nil,
		}},
		"chapters":     map[string]any{"items": []any{}, "enabled": false, "show_on_load": false},
		"privacy_type": "anywhere", "privacy_domains": []any{}, "privacy_email_domains": []any{},
		"privacy_share": map[string]any{}, "poster": nil, "additional_materials": []any{},
		"additional_materials_enabled": false, "annotation_text_enabled": false,
		"annotation_video_enabled": false,
		"play_link":                "https://player.example.com/" + vid,
		"embed_link":               "https://player.example.com/embed/" + vid,
		"hls_link":                 "https://player.example.com/" + vid + "/master.m3u8",
		"subtitles":                []any{}, "subtitles_enabled": false, "tags": []any{}, "player_id": nil,
		"created_at": ts, "updated_at": ts, "deleted_at": nil,
	}
}

func jsonResponse(t *testing.T, status int, v any) Response {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return Response{Status: status, Header: http.Header{"Content-Type": {"application/json; charset=utf-8"}}, Body: b}
}

// The validator must accept a correct response and reject every kind of drift.
func TestValidateResponse(t *testing.T) {
	s := MustLoad(t)
	ctx := context.Background()
	get := httptest.NewRequest(http.MethodGet, "/v1/videos/"+vid, nil)
	params := map[string]string{"video_id": vid}

	tests := []struct {
		name    string
		mutate  func(v map[string]any)
		status  int
		wantErr string
	}{
		{name: "valid video", status: 200},
		{name: "missing field", status: 200, mutate: func(v map[string]any) { delete(v, "hls_link") }, wantErr: "hls_link"},
		{name: "extra field", status: 200, mutate: func(v map[string]any) { v["internal_path"] = "/srv" }, wantErr: "internal_path"},
		{name: "wrong type", status: 200, mutate: func(v map[string]any) { v["duration"] = "66" }, wantErr: "duration"},
		{name: "status outside enum", status: 200, mutate: func(v map[string]any) { v["status"] = "ready" }, wantErr: "status"},
		{name: "progress over 100", status: 200, mutate: func(v map[string]any) { v["progress"] = 101 }, wantErr: "progress"},
		{name: "undocumented status code", status: 202, wantErr: "status is not supported"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := video()
			if tt.mutate != nil {
				tt.mutate(v)
			}
			err := s.ValidateResponse(ctx, "getVideo", get, params, jsonResponse(t, tt.status, map[string]any{"data": v}))
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case tt.wantErr != "" && err == nil:
				t.Fatalf("expected an error mentioning %q", tt.wantErr)
			case tt.wantErr != "" && !strings.Contains(err.Error(), tt.wantErr):
				t.Fatalf("error %q does not mention %q", err, tt.wantErr)
			}
		})
	}
}

func TestValidateEnvelopes(t *testing.T) {
	s := MustLoad(t)
	ctx := context.Background()
	list := httptest.NewRequest(http.MethodGet, "/v1/videos?page=1&per_page=10", nil)
	del := httptest.NewRequest(http.MethodDelete, "/v1/videos/"+vid, nil)
	params := map[string]string{"video_id": vid}
	meta := map[string]any{"pagination": map[string]any{"page": 1, "per_page": 10, "total": 1}, "order": map[string]any{"created_at": "desc"}}

	tests := []struct {
		name  string
		opID  string
		req   *http.Request
		res   Response
		valid bool
	}{
		{"list envelope", "listVideos", list, jsonResponse(t, 200, map[string]any{"meta": meta, "data": []any{video()}}), true},
		{"list without meta", "listVideos", list, jsonResponse(t, 200, map[string]any{"data": []any{video()}}), false},
		{"order direction upper case", "listVideos", list, jsonResponse(t, 200, map[string]any{
			"meta": map[string]any{"pagination": meta["pagination"], "order": map[string]any{"title": "DESC"}}, "data": []any{}}), false},
		{"error envelope", "getVideo", httptest.NewRequest(http.MethodGet, "/v1/videos/"+vid, nil),
			jsonResponse(t, 404, map[string]any{"error": map[string]any{"code": 400404, "message": "not found"}}), true},
		{"error with invalid_params", "updateVideo", httptest.NewRequest(http.MethodPatch, "/v1/videos/"+vid, nil),
			jsonResponse(t, 400, map[string]any{"error": map[string]any{"code": 400400, "message": "validation error",
				"invalid_params": []any{map[string]any{"index": 0, "name": "title", "reason": "required", "message": "title is required"}}}}), true},
		{"error code as string", "getVideo", httptest.NewRequest(http.MethodGet, "/v1/videos/"+vid, nil),
			jsonResponse(t, 404, map[string]any{"error": map[string]any{"code": "400404", "message": "not found"}}), false},
		{"plain-text error", "getVideo", httptest.NewRequest(http.MethodGet, "/v1/videos/"+vid, nil),
			Response{Status: 404, Header: http.Header{"Content-Type": {"text/plain"}}, Body: []byte("404 page not found")}, false},
		{"delete success", "deleteVideo", del, jsonResponse(t, 200, map[string]any{"data": map[string]any{"success": true}}), true},
		{"delete success false", "deleteVideo", del, jsonResponse(t, 200, map[string]any{"data": map[string]any{"success": false}}), false},
		{"embed page html", "embedPage", httptest.NewRequest(http.MethodGet, "/embed/"+vid, nil),
			Response{Status: 200, Header: http.Header{"Content-Type": {"text/html; charset=utf-8"}}, Body: []byte("<!doctype html>")}, true},
		{"embed page as json", "embedPage", httptest.NewRequest(http.MethodGet, "/embed/"+vid, nil),
			jsonResponse(t, 200, map[string]any{}), false},
		{"stable hls redirect", "stableHLSLink", httptest.NewRequest(http.MethodGet, "/"+vid+"/master.m3u8", nil),
			Response{Status: 302, Header: http.Header{"Location": {"https://cdn.example.com/x"}, "Cache-Control": {"no-store"}}}, true},
		{"stable hls redirect cacheable", "stableHLSLink", httptest.NewRequest(http.MethodGet, "/"+vid+"/master.m3u8", nil),
			Response{Status: 302, Header: http.Header{"Location": {"https://cdn.example.com/x"}, "Cache-Control": {"max-age=60"}}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := s.ValidateResponse(ctx, tt.opID, tt.req, params, tt.res)
			if tt.valid && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tt.valid && err == nil {
				t.Fatal("expected a validation error")
			}
		})
	}
}

func TestValidateWebhookPayload(t *testing.T) {
	s := MustLoad(t)
	tests := []struct {
		doc   string
		valid bool
	}{
		{`{"event":"media.update.status","data":{"id":"` + vid + `","status":"done"}}`, true},
		{`{"event":"media.update.status","data":{"id":"` + vid + `","status":"error","message":"ffprobe: no video stream"}}`, true},
		{`{"event":"video.ready","data":{"id":"` + vid + `","status":"done"}}`, false},
		{`{"event":"media.update.status","data":{"id":"` + vid + `","status":"ready"}}`, false},
		{`{"event":"media.update.status","data":{"id":"` + vid + `","status":"done","tenant_id":"x"}}`, false},
	}
	for _, tt := range tests {
		err := s.ValidateSchema("MediaUpdateStatusEvent", []byte(tt.doc))
		if (err == nil) != tt.valid {
			t.Errorf("%s: valid=%v, err=%v", tt.doc, tt.valid, err)
		}
	}
}

func TestMissing(t *testing.T) {
	s := MustLoad(t)
	uncovered, unknown := s.Missing([]string{"getVideo", "listVideos", "noSuchOp"})
	if slices.Contains(uncovered, "getVideo") || !slices.Contains(uncovered, "deleteVideo") {
		t.Fatalf("uncovered = %v", uncovered)
	}
	if !slices.Equal(unknown, []string{"noSuchOp"}) {
		t.Fatalf("unknown = %v", unknown)
	}
}

// kin-openapi is a test-only dependency: no command may link it.
func TestNotLinkedIntoCommands(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not in PATH")
	}
	_, self, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(self), "..", "..", "..")
	cmd := exec.CommandContext(context.Background(), gobin, "list", "-deps", "./cmd/...")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	for _, line := range strings.Split(string(out), "\n") {
		// Test and build tools only (ADR 0013 D3, widened by ADR 0014): the spec parser, the
		// documentation generator and its YAML reader never ship in a binary.
		if strings.HasPrefix(line, "github.com/getkin/kin-openapi") || strings.Contains(line, "/contracttest") ||
			strings.HasPrefix(line, "go.yaml.in/yaml") || strings.HasPrefix(line, "gopkg.in/yaml") ||
			strings.HasSuffix(line, "/internal/docsgen") || strings.HasSuffix(line, "/internal/docsmd") ||
			strings.Contains(line, "/tools/") {
			t.Fatalf("a command depends on %s (test and build tools only)", line)
		}
	}
}

func TestNativeContractLoads(t *testing.T) {
	s := MustLoadNative(t)
	if n := len(s.OperationIDs()); n < 20 {
		t.Fatalf("native contract has %d operations", n)
	}
	for _, id := range s.OperationIDs() {
		_, _, op, _ := s.Operation(id)
		if _, ok := op.Extensions["x-contract"].(string); !ok || op.Summary == "" {
			t.Errorf("%s: missing x-contract or summary", id)
		}
	}
}
