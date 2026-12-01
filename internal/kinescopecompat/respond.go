package kinescopecompat

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"media-service/internal/logx"
)

// Error codes (contract §3). Codes ≥ 409000 marked "ours" are extensions documented in the
// contract; everything else is a documented Kinescope code.
const (
	codeIOError        = 1
	codeNoAuthHeader   = 100101
	codeUnauthorized   = 100102
	codeAccessDenied   = 100103
	codeJSONSyntax     = 400101
	codeJSONType       = 400102
	codeOrderField     = 400216
	codeFolderNotFound = 400236
	codeBadID          = 400301
	codeBadBase58      = 400302
	codeValidation     = 400400
	codeNotFound       = 400404
	codeMethod         = 400405
	codeEditRunning    = 409322
	codeConflict       = 409409 // ours: non-empty project/folder delete, duplicates
	codeTooLarge       = 413413 // ours
	codeRateLimited    = 429429 // ours
	codeInternal       = 500500
	codeNotSupported   = 501501 // ours: Kinescope feature outside our scope
)

// invalidParam is one entry of error.invalid_params.
type invalidParam struct {
	Index   int    `json:"index"`
	Name    string `json:"name"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

// apiError is a Kinescope-style error response.
type apiError struct {
	Status  int
	Code    int
	Message string
	Detail  string
	Invalid []invalidParam
}

func (e *apiError) Error() string { return e.Message }

func errValidation(name, reason, msg string) *apiError {
	return &apiError{Status: http.StatusBadRequest, Code: codeValidation, Message: "validation error",
		Invalid: []invalidParam{{Name: name, Reason: reason, Message: msg}}}
}

func errNotFound() *apiError {
	return &apiError{Status: http.StatusNotFound, Code: codeNotFound, Message: "not found"}
}

func errConflict(msg string) *apiError {
	return &apiError{Status: http.StatusConflict, Code: codeConflict, Message: msg}
}

func errNotSupported(feature string) *apiError {
	return &apiError{Status: http.StatusNotImplemented, Code: codeNotSupported,
		Message: "not supported by this Kinescope-compatible API: " + feature}
}

type errorBody struct {
	Code          int            `json:"code"`
	Message       string         `json:"message"`
	Detail        string         `json:"detail,omitempty"`
	InvalidParams []invalidParam `json:"invalid_params,omitempty"`
	Path          string         `json:"path,omitempty"`
	Timestamp     string         `json:"timestamp,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeErr writes e, or a 500500 for any other error (logged, details hidden).
func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	var e *apiError
	if !errors.As(err, &e) {
		logx.From(r.Context()).Error("compat request failed", "path", r.URL.Path, "err", err)
		e = &apiError{Status: http.StatusInternalServerError, Code: codeInternal, Message: "no message available"}
	}
	b := errorBody{Code: e.Code, Message: e.Message, Detail: e.Detail, InvalidParams: e.Invalid}
	if e.Status >= 500 {
		b.Detail = ""
		b.Path = r.URL.Path
		b.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	}
	writeJSON(w, e.Status, map[string]any{"error": b})
}

// writeData writes 200 {"data": v}.
func writeData(w http.ResponseWriter, v any) { writeJSON(w, http.StatusOK, map[string]any{"data": v}) }

func writeSuccess(w http.ResponseWriter) {
	writeData(w, map[string]bool{"success": true})
}

const maxJSONBody = 1 << 20

// decodeJSON reads a JSON body into v. Unknown fields are ignored (clients written for the full
// Kinescope API may send more); wrong types and malformed JSON are 400 with Kinescope codes.
func decodeJSON(r *http.Request, v any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBody+1))
	if err != nil {
		return &apiError{Status: http.StatusBadRequest, Code: codeIOError, Message: "io error"}
	}
	if len(body) > maxJSONBody {
		return &apiError{Status: http.StatusRequestEntityTooLarge, Code: codeTooLarge, Message: "request body is larger than 1 MB"}
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return &apiError{Status: http.StatusBadRequest, Code: codeIOError, Message: "io error"}
	}
	if err := json.Unmarshal(body, v); err != nil {
		var se *json.SyntaxError
		var te *json.UnmarshalTypeError
		switch {
		case errors.As(err, &se):
			return &apiError{Status: http.StatusBadRequest, Code: codeJSONSyntax, Message: "json syntax error",
				Detail: fmt.Sprintf("offset %d: %s", se.Offset, se.Error())}
		case errors.As(err, &te):
			return &apiError{Status: http.StatusBadRequest, Code: codeJSONType, Message: "json type error",
				Detail: fmt.Sprintf("field %q: expected %s", te.Field, te.Type)}
		}
		return &apiError{Status: http.StatusBadRequest, Code: codeJSONSyntax, Message: "json syntax error", Detail: err.Error()}
	}
	return nil
}

// ts formats a timestamp like Kinescope (RFC 3339, UTC, microseconds).
func ts(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000000Z07:00") }

func tsp(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := ts(*t)
	return &s
}
