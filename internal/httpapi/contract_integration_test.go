package httpapi_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"media-service/internal/kinescopecompat/contracttest"
)

type contract struct {
	t       *testing.T
	e       *env
	spec    *contracttest.Spec
	covered map[string]bool
}

type cres struct {
	contracttest.Response
	req *http.Request
}

func (c *contract) do(method, path, key string, hdr map[string]string, body []byte) cres {
	c.t.Helper()
	u := path
	if !strings.HasPrefix(u, "http") {
		u = c.e.srv.URL + path
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, _ := http.NewRequestWithContext(context.Background(), method, u, rd)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	r, err := contracttest.FromHTTP(res)
	if err != nil {
		c.t.Fatal(err)
	}
	return cres{Response: r, req: req}
}

func (c *contract) op(opID string, params map[string]string, r cres, want int) cres {
	c.t.Helper()
	c.covered[opID] = true
	if r.Status != want {
		c.t.Errorf("%s %s: status %d, want %d; body %s", r.req.Method, r.req.URL.Path, r.Status, want, r.Body)
	}
	if err := c.spec.ValidateResponse(context.Background(), opID, r.req, params, r.Response); err != nil {
		c.t.Errorf("contract: %v", err)
	}
	return r
}

func jsonOf(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	return m
}

var jsonHdr = map[string]string{"Content-Type": "application/json"}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func multipartBody(fields map[string]string, file []byte) ([]byte, string) {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for k, v := range fields {
		_ = w.WriteField(k, v)
	}
	fw, _ := w.CreateFormFile("file", "lesson.srt")
	_, _ = fw.Write(file)
	_ = w.Close()
	return b.Bytes(), w.FormDataContentType()
}

const srt = "1\n00:00:01,000 --> 00:00:02,000\nSalom\n"

// TestNativeContract calls every operation of docs/api/openapi.yaml and validates status,
// headers and body; TestNativeContractCoverage-like check at the end: nothing may be missing.
func TestNativeContract(t *testing.T) {
	e := newEnv(t)
	c := &contract{t: t, e: e, spec: contracttest.MustLoadNative(t), covered: map[string]bool{}}
	tn, key := e.tenantWithKey(t, 1<<30)
	ctx := context.Background()
	P := func(kv ...string) map[string]string {
		m := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}

	// ---- videos + tus upload
	r := c.op("createVideo", nil, c.do("POST", "/v1/videos", key, jsonHdr, mustJSON(map[string]any{"title": "Dars 1", "size_bytes": 10})), 201)
	created := jsonOf(t, r.Body)
	vid := created["video"].(map[string]any)["id"].(string)
	upTok := created["upload"].(map[string]any)["token"].(string)
	c.op("createVideo", nil, c.do("POST", "/v1/videos", key, jsonHdr, []byte(`{"title":`)), 400)
	c.op("createVideo", nil, c.do("POST", "/v1/videos", "", jsonHdr, mustJSON(map[string]any{"title": "x"})), 401)
	c.op("createVideo", nil, c.do("POST", "/v1/videos", key, jsonHdr, mustJSON(map[string]any{"title": "x", "size_bytes": 1 << 40})), 413)
	meta := "video_id " + base64.StdEncoding.EncodeToString([]byte(vid))
	r = c.op("tusCreate", nil, c.do("POST", "/v1/uploads/", upTok, map[string]string{"Tus-Resumable": "1.0.0", "Upload-Length": "10", "Upload-Metadata": meta}, nil), 201)
	loc := r.Header.Get("Location")
	if !strings.HasPrefix(loc, "http") {
		loc = e.srv.URL + loc
	}
	uid := loc[strings.LastIndex(loc, "/")+1:]
	r = c.op("tusHead", P("upload_id", uid), c.do("HEAD", loc, upTok, map[string]string{"Tus-Resumable": "1.0.0"}, nil), 200)
	if r.Header.Get("Upload-Offset") != "0" {
		t.Errorf("offset %q", r.Header.Get("Upload-Offset"))
	}
	patch := map[string]string{"Tus-Resumable": "1.0.0", "Upload-Offset": "0", "Content-Type": "application/offset+octet-stream"}
	c.op("tusPatch", P("upload_id", uid), c.do("PATCH", loc, upTok, patch, []byte("01234")), 204)
	// behind the stored offset (a re-sent chunk): continued from the stored offset (ADR 0015)
	r = c.op("tusPatch", P("upload_id", uid), c.do("PATCH", loc, upTok, patch, []byte("01")), 204)
	if r.Header.Get("Upload-Offset") != "5" {
		t.Errorf("re-sent chunk: offset %q, want 5", r.Header.Get("Upload-Offset"))
	}
	patch["Upload-Offset"] = "7" // ahead of the stored offset: 409, the client asks HEAD
	c.op("tusPatch", P("upload_id", uid), c.do("PATCH", loc, upTok, patch, []byte("xx")), 409)
	patch["Upload-Offset"] = "5"
	c.op("tusPatch", P("upload_id", uid), c.do("PATCH", loc, upTok, patch, []byte("56789")), 204)
	c.op("tusCreate", nil, c.do("POST", "/v1/uploads/", upTok, map[string]string{"Tus-Resumable": "1.0.0", "Upload-Length": "10", "Upload-Metadata": meta}, nil), 409)
	c.op("tusCreate", nil, c.do("POST", "/v1/uploads/", key, map[string]string{"Tus-Resumable": "1.0.0", "Upload-Length": "10"}, nil), 400)
	c.op("tusCreate", nil, c.do("POST", "/v1/uploads/", "", map[string]string{"Tus-Resumable": "1.0.0", "Upload-Length": "10", "Upload-Metadata": meta}, nil), 401)

	r = c.op("getVideo", P("id", vid), c.do("GET", "/v1/videos/"+vid, key, nil, nil), 200)
	if jsonOf(t, r.Body)["status"] != "uploaded" {
		t.Errorf("after tus: %s", r.Body)
	}
	c.op("getVideo", P("id", "x"), c.do("GET", "/v1/videos/00000000-0000-4000-8000-000000000000", key, nil, nil), 404)
	c.op("listVideos", nil, c.do("GET", "/v1/videos?limit=1", key, nil, nil), 200)
	c.op("listVideos", nil, c.do("GET", "/v1/videos?limit=500", key, nil, nil), 400)

	// ---- playback
	ready := e.readyVideo(t, tn.ID)
	c.op("createPlaybackToken", P("id", vid), c.do("POST", "/v1/videos/"+vid+"/playback-token", key, jsonHdr, mustJSON(map[string]any{})), 409)
	r = c.op("createPlaybackToken", P("id", ready), c.do("POST", "/v1/videos/"+ready+"/playback-token", key, jsonHdr,
		mustJSON(map[string]any{"viewer_id": "talaba-1", "ttl_seconds": 3600})), 201)
	pt := jsonOf(t, r.Body)
	c.op("createPlaybackToken", P("id", ready), c.do("POST", "/v1/videos/"+ready+"/playback-token", key, jsonHdr, mustJSON(map[string]any{"ttl_seconds": 5})), 400)
	eu, _ := url.Parse(pt["embed_url"].(string))
	c.op("embedPage", P("id", ready), c.do("GET", "/embed/"+ready+"?"+eu.RawQuery, "", nil, nil), 200)
	c.op("embedPage", P("id", ready), c.do("GET", "/embed/"+ready+"?token=bad", "", nil, nil), 403)

	// ---- tracks
	tv := e.transcodedVideo(t, key)
	if _, err := e.pool.Exec(ctx, `UPDATE videos SET audio_layout = 'demuxed' WHERE id = $1`, tv); err != nil {
		t.Fatal(err)
	}
	body, ct := multipartBody(map[string]string{"language": "uz", "label": "Oʻzbekcha", "default": "true"}, []byte(srt))
	r = c.op("addSubtitle", P("id", tv), c.do("POST", "/v1/videos/"+tv+"/subtitles", key, map[string]string{"Content-Type": ct}, body), 201)
	sid := jsonOf(t, r.Body)["id"].(string)
	bad, ct2 := multipartBody(map[string]string{"language": "uz"}, []byte("not a subtitle"))
	c.op("addSubtitle", P("id", tv), c.do("POST", "/v1/videos/"+tv+"/subtitles", key, map[string]string{"Content-Type": ct2}, bad), 400)
	c.op("updateSubtitle", P("id", tv, "sid", sid), c.do("PATCH", "/v1/videos/"+tv+"/subtitles/"+sid, key, jsonHdr, mustJSON(map[string]any{"offset_ms": 500, "label": "Uzbek"})), 200)
	rb, ct3 := multipartBody(nil, []byte(srt))
	c.op("replaceSubtitle", P("id", tv, "sid", sid), c.do("PUT", "/v1/videos/"+tv+"/subtitles/"+sid+"/file", key, map[string]string{"Content-Type": ct3}, rb), 200)
	r = c.op("createAudioTrack", P("id", tv), c.do("POST", "/v1/videos/"+tv+"/audio-tracks", key, jsonHdr, mustJSON(map[string]any{"language": "ru", "label": "Русский", "size_bytes": 1000})), 201)
	aid := jsonOf(t, r.Body)["audio_track"].(map[string]any)["id"].(string)
	c.op("createAudioTrack", P("id", tv), c.do("POST", "/v1/videos/"+tv+"/audio-tracks", key, jsonHdr, mustJSON(map[string]any{"label": "no language", "size_bytes": 1000})), 400)
	c.op("updateAudioTrack", P("id", tv, "aid", aid), c.do("PATCH", "/v1/videos/"+tv+"/audio-tracks/"+aid, key, jsonHdr, mustJSON(map[string]any{"label": "Rus tili"})), 200)
	c.op("listTracks", P("id", tv), c.do("GET", "/v1/videos/"+tv+"/tracks", key, nil, nil), 200)
	c.op("deleteAudioTrack", P("id", tv, "aid", aid), c.do("DELETE", "/v1/videos/"+tv+"/audio-tracks/"+aid, key, nil, nil), 204)
	c.op("deleteSubtitle", P("id", tv, "sid", sid), c.do("DELETE", "/v1/videos/"+tv+"/subtitles/"+sid, key, nil, nil), 204)
	c.op("deleteSubtitle", P("id", tv, "sid", sid), c.do("DELETE", "/v1/videos/"+tv+"/subtitles/"+sid, key, nil, nil), 404)

	// ---- webhooks
	r = c.op("createWebhook", nil, c.do("POST", "/v1/webhooks", key, jsonHdr, mustJSON(map[string]any{"url": "https://lms.example.uz/hooks/media",
		"events": []string{"video.ready", "video.failed"}})), 201)
	hid := jsonOf(t, r.Body)["id"].(string)
	c.op("createWebhook", nil, c.do("POST", "/v1/webhooks", key, jsonHdr, mustJSON(map[string]any{"url": "https://lms.example.uz/h", "events": []string{"video.exploded"}})), 400)
	c.op("listWebhooks", nil, c.do("GET", "/v1/webhooks", key, nil, nil), 200)
	c.op("testWebhook", P("id", hid), c.do("POST", "/v1/webhooks/"+hid+"/test", key, nil, nil), 202)
	c.op("listDeliveries", P("id", hid), c.do("GET", "/v1/webhooks/"+hid+"/deliveries", key, nil, nil), 200)
	c.op("deleteWebhook", P("id", hid), c.do("DELETE", "/v1/webhooks/"+hid, key, nil, nil), 204)
	c.op("deleteWebhook", P("id", hid), c.do("DELETE", "/v1/webhooks/"+hid, key, nil, nil), 404)

	c.op("deleteVideo", P("id", vid), c.do("DELETE", "/v1/videos/"+vid, key, nil, nil), 204)
	c.op("deleteVideo", P("id", vid), c.do("DELETE", "/v1/videos/"+vid, key, nil, nil), 404)

	var ids []string
	for id := range c.covered {
		ids = append(ids, id)
	}
	if uncovered, unknown := c.spec.Missing(ids); len(uncovered) > 0 || len(unknown) > 0 {
		t.Fatalf("native operations without a contract test: %v (unknown: %v)", uncovered, unknown)
	}
}
