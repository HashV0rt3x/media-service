package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"media-service/internal/logx"
)

type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		logx.From(r.Context()).Warn("write json response", "err", err)
	}
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, msg string) {
	writeJSON(w, r, status, errorBody{Error: errorDetail{Code: code, Message: msg, RequestID: RequestIDFrom(r.Context())}})
}

// maxJSONBody bounds request bodies of JSON endpoints.
const maxJSONBody = 64 << 10

// decodeJSON strictly decodes a JSON request body into dst, writing a 400 on failure.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var mbe *http.MaxBytesError
		switch {
		case errors.Is(err, io.EOF):
			writeError(w, r, http.StatusBadRequest, "invalid_body", "request body is empty")
		case errors.As(err, &mbe):
			writeError(w, r, http.StatusRequestEntityTooLarge, "too_large", "request body too large")
		default:
			writeError(w, r, http.StatusBadRequest, "invalid_body", "invalid JSON body: "+err.Error())
		}
		return false
	}
	if dec.More() {
		writeError(w, r, http.StatusBadRequest, "invalid_body", "request body must contain a single JSON object")
		return false
	}
	return true
}
