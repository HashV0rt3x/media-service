package kinescopecompat_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"media-service/internal/db"
	"media-service/internal/storage"
)

func jsonBody(v any) []byte { b, _ := json.Marshal(v); return b }

func (e *env) jobCount(kind, argKey, argVal string) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM river_job WHERE kind = $1 AND args->>$2 = $3`, kind, argKey, argVal).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// TestContractUploaderHost: every uploader operation of the contract (contract §11).
func TestContractUploaderHost(t *testing.T) {
	e := newEnv(t)
	a := e.tenant("Alpha")
	ctx := context.Background()
	tok := a.token
	json := map[string]string{"Content-Type": "application/json"}
	projects := e.call("GET", "/v1/projects", tok, nil).list(t)
	defP := projects[0].(map[string]any)["id"].(string)
	file := bytes.Repeat([]byte("0123456789"), 1000) // 10 000 bytes

	// ---- /v2/init + tus HEAD/PATCH (resumable, two chunks)
	r := e.callURL("POST", e.up.URL+"/v2/init", tok, jsonBody(map[string]any{"type": "video", "parent_id": defP, "title": "Dars (tus)",
		"filename": "dars.mp4", "filesize": len(file), "description": "tus yuklash", "client_ip": "203.0.113.1"}), json)
	e.op("uploadInit", nil, r, 200)
	vid, endpoint := r.data(t)["id"].(string), r.data(t)["endpoint"].(string)
	if !strings.HasPrefix(endpoint, e.up.URL+"/v2/upload/") || strings.Contains(endpoint, vid) {
		t.Fatalf("endpoint %q must be a separate capability on the uploader host", endpoint)
	}
	upID := strings.TrimPrefix(endpoint, e.up.URL+"/v2/upload/")
	P := map[string]string{"upload_id": upID}
	tus := map[string]string{"Tus-Resumable": "1.0.0"}
	r = e.callURL("HEAD", endpoint, "", nil, tus)
	e.op("uploadTusHead", P, r, 200)
	if r.Header.Get("Upload-Offset") != "0" || r.Header.Get("Upload-Length") != strconv.Itoa(len(file)) {
		t.Fatalf("HEAD: %v", r.Header)
	}
	patch := func(off int, chunk []byte) resp {
		return e.callURL("PATCH", endpoint, "", chunk, map[string]string{"Tus-Resumable": "1.0.0", "Upload-Offset": strconv.Itoa(off),
			"Content-Type": "application/offset+octet-stream"})
	}
	r = patch(0, file[:4000])
	e.op("uploadTusPatch", P, r, 204)
	e.op("uploadTusPatch", P, patch(4010, file[4010:4020]), 409) // ahead of the stored offset
	r = patch(0, file[:10])                                      // a re-sent chunk: continued from the stored offset
	e.op("uploadTusPatch", P, r, 204)
	if r.Header.Get("Upload-Offset") != "4000" {
		t.Fatalf("re-sent chunk: offset %q", r.Header.Get("Upload-Offset"))
	}
	r = e.callURL("HEAD", endpoint, "", nil, tus)
	if r.Header.Get("Upload-Offset") != "4000" {
		t.Fatalf("resume offset %q", r.Header.Get("Upload-Offset"))
	}
	e.op("uploadTusPatch", P, patch(4000, file[4000:]), 204)
	v, _ := e.videos.GetAny(ctx, vid)
	if v.Status != "uploaded" || v.Description != "tus yuklash" || e.jobCount("transcode", "video_id", vid) != 1 {
		t.Fatalf("after tus: status %s, description %q, jobs %d", v.Status, v.Description, e.jobCount("transcode", "video_id", vid))
	}
	if got, _ := e.store.Size(ctx, storage.UploadKey(vid)); got != int64(len(file)) {
		t.Fatalf("stored %d bytes", got)
	}
	// a finished endpoint is gone
	e.op("uploadTusPatch", P, patch(10000, []byte("x")), 404)

	// ---- /v2/init without filesize + plain POST of the file
	r = e.callURL("POST", e.up.URL+"/v2/init", tok, jsonBody(map[string]any{"type": "video", "parent_id": defP, "title": "Dars (POST)"}), json)
	endpoint2 := r.data(t)["endpoint"].(string)
	r = e.callURL("POST", endpoint2, "", file, map[string]string{"Content-Type": "video/mp4"})
	e.op("uploadSendFile", map[string]string{"upload_id": strings.TrimPrefix(endpoint2, e.up.URL+"/v2/upload/")}, r, 200)
	if d := r.data(t); d["status"] != "pre-processing" || d["play_link"] != playerBase+"/"+d["id"].(string) {
		t.Errorf("plain POST: %s", r.Body)
	}
	e.op("uploadSendFile", map[string]string{"upload_id": "x"}, e.callURL("POST", endpoint2, "", file, nil), 404) // used once
	e.op("uploadSendFile", map[string]string{"upload_id": "x"}, e.callURL("POST", e.up.URL+"/v2/upload/6a8c1f0e-2b3d-4c5e-9f70-8192a3b4c5d6", "", file, nil), 404)

	// ---- /v2/init errors
	for _, c := range []struct {
		body map[string]any
		want int
	}{
		{map[string]any{"type": "attachment", "video_id": vid}, 501},
		{map[string]any{"type": "video", "parent_id": defP, "title": "x", "preview": map[string]any{"start": 1, "length": 5, "quality": "360p"}}, 501},
		{map[string]any{"type": "film"}, 400},
		{map[string]any{"type": "video", "title": "no parent"}, 400},
		{map[string]any{"type": "video", "parent_id": "6a8c1f0e-2b3d-4c5e-9f70-8192a3b4c5d6", "title": "unknown parent"}, 400},
		{map[string]any{"type": "video", "parent_id": defP, "title": "too big", "filesize": 1 << 40}, 413},
	} {
		e.op("uploadInit", nil, e.callURL("POST", e.up.URL+"/v2/init", tok, jsonBody(c.body), json), c.want)
	}

	// ---- /v2/video: raw body
	hdr := map[string]string{"X-Parent-ID": defP, "X-Video-Title": "Dars (bitta so'rov)", "X-Video-Description": "tavsif",
		"X-File-Name": "dars.mp4", "Content-Type": "video/mp4"}
	r = e.callURL("POST", e.up.URL+"/v2/video", tok, file, hdr)
	e.op("uploadVideo", nil, r, 200)
	if r.data(t)["status"] != "pre-processing" || r.data(t)["project_id"] != defP {
		t.Errorf("single request: %s", r.Body)
	}
	// X-Video-URL: a download job, status pending until the file arrives
	r = e.callURL("POST", e.up.URL+"/v2/video", tok, nil, map[string]string{"X-Parent-ID": defP, "X-Video-Title": "Dars (URL)",
		"X-Video-URL": "https://cdn.example.com/lesson.mp4"})
	e.op("uploadVideo", nil, r, 200)
	urlVideo := r.data(t)["id"].(string)
	var upRow db.CompatUpload
	if err := e.pool.QueryRow(ctx, `SELECT id FROM compat_uploads WHERE video_id = $1`, urlVideo).Scan(&upRow.ID); err != nil || e.jobCount("url_import", "upload_id", upRow.ID) != 1 {
		t.Fatalf("url import job: %v", err)
	}
	for _, c := range []struct {
		h    map[string]string
		want int
	}{
		{map[string]string{"X-Parent-ID": defP, "X-Video-Title": "yt", "X-Video-URL": "https://www.youtube.com/watch?v=abc"}, 501},
		{map[string]string{"X-Parent-ID": defP, "X-Video-Title": "trim", "X-Video-Trim": `{"start":1}`}, 501},
		{map[string]string{"X-Parent-ID": defP, "X-Video-Title": "bad url", "X-Video-URL": "file:///etc/passwd"}, 400},
		{map[string]string{"X-Video-Title": "no parent"}, 400},
		{map[string]string{"X-Parent-ID": defP}, 400}, // no title
	} {
		e.op("uploadVideo", nil, e.callURL("POST", e.up.URL+"/v2/video", tok, []byte("data"), c.h), c.want)
	}
	// replace: the video stays "done", a second replace while one runs is 409322
	ready := e.readyVideo(a.ID, "Asl dars", nil)
	rh := map[string]string{"X-Replace-Video-ID": ready.ID, "X-Video-Title": "Yangi nom", "Content-Type": "video/mp4"}
	r = e.callURL("POST", e.up.URL+"/v2/video", tok, file, rh)
	e.op("uploadVideo", nil, r, 200)
	if r.data(t)["id"] != ready.ID || r.data(t)["status"] != "done" || r.data(t)["title"] != "Yangi nom" || e.jobCount("replace", "video_id", ready.ID) != 1 {
		t.Fatalf("replace: %s", r.Body)
	}
	r = e.callURL("POST", e.up.URL+"/v2/video", tok, file, rh)
	e.op("uploadVideo", nil, r, 409)
	if r.errCode(t) != 409322 {
		t.Errorf("second replace: %s", r.Body)
	}
	// init type replace (tus)
	other := e.readyVideo(a.ID, "Boshqa dars", nil)
	r = e.callURL("POST", e.up.URL+"/v2/init", tok, jsonBody(map[string]any{"type": "replace", "video_id": other.ID, "filesize": 10}), json)
	e.op("uploadInit", nil, r, 200)
	ep := r.data(t)["endpoint"].(string)
	if r := e.callURL("PATCH", ep, "", []byte("0123456789"), map[string]string{"Tus-Resumable": "1.0.0", "Upload-Offset": "0",
		"Content-Type": "application/offset+octet-stream"}); r.Status != 204 || e.jobCount("replace", "video_id", other.ID) != 1 {
		t.Fatalf("tus replace: %d %s", r.Status, r.Body)
	}

	// ---- /v2/poster
	r = e.callURL("POST", e.up.URL+"/v2/poster", tok, nil, map[string]string{"X-Video-ID": ready.ID, "X-Poster-URL": "https://cdn.example.com/p.png"})
	e.op("uploadPosterByURL", nil, r, 200)
	if r.data(t)["status"] != "processing" || e.jobCount("poster", "poster_id", r.data(t)["id"].(string)) != 1 {
		t.Errorf("poster by url: %s", r.Body)
	}
	e.op("uploadPosterByURL", nil, e.callURL("POST", e.up.URL+"/v2/poster", tok, nil, map[string]string{"X-Video-ID": ready.ID, "X-Poster-URL": "javascript:alert(1)"}), 400)
	e.op("uploadPosterByURL", nil, e.callURL("POST", e.up.URL+"/v2/poster", tok, nil, map[string]string{"X-Video-ID": "6a8c1f0e-2b3d-4c5e-9f70-8192a3b4c5d6", "X-Poster-URL": "https://cdn.example.com/p.png"}), 404)

	// ---- auth on the uploader host, isolation, out of scope
	if r := e.callURL("POST", e.up.URL+"/v2/init", "", jsonBody(map[string]any{"type": "video"}), json); r.Status != 400 || r.errCode(t) != 100101 {
		t.Errorf("no token: %d %s", r.Status, r.Body)
	}
	if r := e.callURL("POST", e.up.URL+"/v2/video", a.readOnly, file, hdr); r.Status != 403 {
		t.Errorf("read-only token uploads: %d", r.Status)
	}
	b := e.tenant("Bravo")
	if r := e.callURL("POST", e.up.URL+"/v2/video", b.token, file, map[string]string{"X-Replace-Video-ID": other.ID, "X-Video-Title": "hijack"}); r.Status != 404 {
		t.Errorf("B replaces A's video: %d", r.Status)
	}
	if r := e.callURL("POST", e.up.URL+"/v2/init", b.token, jsonBody(map[string]any{"type": "video", "parent_id": defP, "title": "x"}), json); r.Status != 400 {
		t.Errorf("B uploads into A's project: %d %s", r.Status, r.Body)
	}
	list, _ := e.spec.OutOfScope()
	for _, o := range list {
		if o.Host == "uploader" {
			if r := e.callURL(o.Method, e.up.URL+o.Path, tok, nil, nil); r.Status != 501 || r.errCode(t) != 501501 {
				t.Errorf("%s %s: %d", o.Method, o.Path, r.Status)
			}
		}
	}
}

// An upload endpoint expires after 24 hours.
func TestUploadEndpointExpires(t *testing.T) {
	e := newEnv(t)
	a := e.tenant("Alpha")
	defP := e.call("GET", "/v1/projects", a.token, nil).list(t)[0].(map[string]any)["id"].(string)
	r := e.callURL("POST", e.up.URL+"/v2/init", a.token, jsonBody(map[string]any{"type": "video", "parent_id": defP, "title": "x", "filesize": 5}),
		map[string]string{"Content-Type": "application/json"})
	ep := r.data(t)["endpoint"].(string)
	if _, err := e.pool.Exec(context.Background(), `UPDATE compat_uploads SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if r := e.callURL("HEAD", ep, "", nil, map[string]string{"Tus-Resumable": "1.0.0"}); r.Status != http.StatusNotFound {
		t.Fatalf("expired endpoint: %d", r.Status)
	}
}
