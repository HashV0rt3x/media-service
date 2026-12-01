package admin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"media-service/internal/auth"
)

// postFile submits a multipart form (with the session's CSRF token) like the tracks tab does.
func (b *browser) postFile(path string, fields map[string]string, data []byte) (*http.Response, string) {
	b.e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("_csrf", formCSRF(mustPage(b, "/admin/account")))
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	fw, _ := mw.CreateFormFile("file", "subs.srt")
	_, _ = fw.Write(data)
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, b.e.srv.URL+path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Test-IP", b.ip)
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		b.e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func (f *fixture) subtitleLabels(videoID string) map[string]string {
	rows, err := f.e.pool.Query(context.Background(), `SELECT label, vtt FROM subtitle_tracks WHERE video_id = $1`, videoID)
	if err != nil {
		f.e.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var l, v string
		_ = rows.Scan(&l, &v)
		out[l] = v
	}
	return out
}

// TestTracksTab: the "Til va subtitrlar" tab for each role, every subtitle action through the
// real forms, the audio upload registration, audit entries and "no re-transcode".
func TestTracksTab(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	markReady(t, f.e, f.videoA.ID)
	if _, err := f.e.pool.Exec(ctx, `UPDATE videos SET duration_seconds = 40 WHERE id = $1`, f.videoA.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.e.pool.Exec(ctx, `INSERT INTO renditions (video_id, name, width, height, bitrate_bps, codecs, status)
		VALUES ($1, '360p', 640, 360, 800000, 'avc1.4d401e', 'ready')`, f.videoA.ID); err != nil {
		t.Fatal(err)
	}
	tab := "/admin/videos/" + f.videoA.ID + "?tab=tracks"
	base := "/admin/videos/" + f.videoA.ID

	// who sees what
	for role, edit := range map[string]bool{"viewer-a": false, "editor-a": true, "admin-a": true, "platform": true} {
		r, page := f.browsers[role].get(tab)
		if r.StatusCode != 200 || !strings.Contains(page, `id="tab-tracks" aria-current="page"`) || !strings.Contains(page, `id="subtitle-tracks"`) {
			t.Fatalf("%s: %d", role, r.StatusCode)
		}
		if got := strings.Contains(page, `id="subtitle-form"`) && strings.Contains(page, `id="audio-form"`) && strings.Contains(page, "/delete\""); got != edit {
			t.Errorf("%s: edit controls shown=%v, want %v", role, got, edit)
		}
	}
	if r, _ := f.browsers["admin-b"].get(tab); r.StatusCode != 404 {
		t.Errorf("admin-b on A's tracks tab: %d", r.StatusCode)
	}

	ed := f.browsers["editor-a"]
	before := len(f.subtitleLabels(f.videoA.ID))
	// add: Uzbek UTF-8 with malicious markup, default
	r, _ := ed.postFile(base+"/subtitles", map[string]string{"language": "uz", "default": "1"},
		[]byte("1\n00:00:01,000 --> 00:00:03,000\n<script>alert(1)</script>Oʻzbekiston <b>gʻalaba</b>\n"))
	if r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != tab+"&msg=ok.created" {
		t.Fatalf("add uz: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	// add: Russian in Windows-1251 with an offset
	r, _ = ed.postFile(base+"/subtitles", map[string]string{"language": "ru", "offset_ms": "-750"},
		append([]byte("1\r\n00:00:02,000 --> 00:00:04,000\r\n"), 0xCF, 0xF0, 0xE8, 0xE2, 0xE5, 0xF2, '\r', '\n'))
	if r.StatusCode != http.StatusSeeOther {
		t.Fatalf("add ru: %d", r.StatusCode)
	}
	labels := f.subtitleLabels(f.videoA.ID)
	if len(labels) != before+2 || !strings.Contains(labels["Oʻzbekcha"], "Oʻzbekiston <b>gʻalaba</b>") || strings.Contains(labels["Oʻzbekcha"], "script") ||
		!strings.Contains(labels["Русский"], "Привет") {
		t.Fatalf("stored: %+v", labels)
	}
	page := mustPage(ed, tab)
	for _, want := range []string{"Oʻzbekcha", "Русский", "-750 ms", "Standart"} {
		if !strings.Contains(page, want) {
			t.Errorf("tab lacks %q", want)
		}
	}
	// a broken file: the tab is shown again with the line of the error (uz UI)
	r, page = ed.postFile(base+"/subtitles", map[string]string{"language": "en"}, []byte("1\n00:00:01,000 --> 00:00:02,000\nok\n\n2\n00:00:05 --> nope\n"))
	if r.StatusCode != 400 || !strings.Contains(page, `id="track-error"`) || !strings.Contains(page, "6-qatorda xato") {
		t.Errorf("parse error: %d", r.StatusCode)
	}
	// update, replace, delete
	var uzID, ruID string
	_ = f.e.pool.QueryRow(ctx, `SELECT id FROM subtitle_tracks WHERE video_id = $1 AND language = 'uz'`, f.videoA.ID).Scan(&uzID)
	_ = f.e.pool.QueryRow(ctx, `SELECT id FROM subtitle_tracks WHERE video_id = $1 AND language = 'ru' AND label = 'Русский'`, f.videoA.ID).Scan(&ruID)
	r, _ = ed.post(base+"/subtitles/"+ruID+"/update", url.Values{"language": {"ru"}, "label": {"Rus tili"}, "offset_ms": {"+1200"}, "forced": {"1"}, "default": {"1"}})
	if r.StatusCode != http.StatusSeeOther {
		t.Fatalf("update: %d", r.StatusCode)
	}
	var off int
	var forced, def bool
	_ = f.e.pool.QueryRow(ctx, `SELECT offset_ms, is_forced, is_default FROM subtitle_tracks WHERE id = $1`, ruID).Scan(&off, &forced, &def)
	var uzDefault bool
	_ = f.e.pool.QueryRow(ctx, `SELECT is_default FROM subtitle_tracks WHERE id = $1`, uzID).Scan(&uzDefault)
	if off != 1200 || !forced || !def || uzDefault {
		t.Errorf("after update: offset %d forced %v default %v (uz default %v)", off, forced, def, uzDefault)
	}
	if r, _ = ed.postFile(base+"/subtitles/"+uzID+"/replace", nil, []byte("WEBVTT\n\n00:05.000 --> 00:06.000\nyangi matn\n")); r.StatusCode != http.StatusSeeOther {
		t.Errorf("replace: %d", r.StatusCode)
	}
	if !strings.Contains(f.subtitleLabels(f.videoA.ID)["Oʻzbekcha"], "yangi matn") {
		t.Error("replace not stored")
	}
	if r, _ = ed.post(base+"/subtitles/"+uzID+"/delete", nil); r.StatusCode != http.StatusSeeOther {
		t.Errorf("delete: %d", r.StatusCode)
	}
	if _, ok := f.subtitleLabels(f.videoA.ID)["Oʻzbekcha"]; ok {
		t.Error("not deleted")
	}

	// audio: registration returns a tus token scoped to the new track
	csrf := formCSRF(mustPage(ed, "/admin/account"))
	r2, body := ed.doJSON(base+"/audio", `{"language":"kk","size_bytes":1234,"default":true}`, csrf)
	var ca struct {
		Track struct {
			ID    string `json:"id"`
			Label string `json:"label"`
		} `json:"track"`
		Token    string `json:"token"`
		Endpoint string `json:"endpoint"`
	}
	if r2.StatusCode != 201 || json.Unmarshal([]byte(body), &ca) != nil || ca.Track.Label != "Қазақша" || ca.Endpoint != "/v1/uploads/" {
		t.Fatalf("create audio: %d %s", r2.StatusCode, body)
	}
	c, err := auth.NewSigner(strings.Repeat("t", 32)).Verify(auth.KindUpload, ca.Token)
	if err != nil || c.TrackID != ca.Track.ID || c.VideoID != f.videoA.ID || c.TenantID != f.tA.ID {
		t.Errorf("token claims %+v %v", c, err)
	}
	if r2, body = ed.doJSON(base+"/audio", `{"language":"xx","size_bytes":10}`, csrf); r2.StatusCode != 400 || !strings.Contains(body, "error") {
		t.Errorf("bad language: %d %s", r2.StatusCode, body)
	}
	if r2, _ = f.browsers["viewer-a"].doJSON(base+"/audio", `{"language":"kk","size_bytes":10}`, csrf); r2.StatusCode != 403 {
		t.Errorf("viewer audio: %d", r2.StatusCode)
	}
	if r, _ = ed.post(base+"/audio/"+ca.Track.ID+"/update", url.Values{"label": {"Qozoq"}, "language": {"kk"}}); r.StatusCode != http.StatusSeeOther {
		t.Errorf("audio update: %d", r.StatusCode)
	}
	if r, _ = ed.post(base+"/audio/"+ca.Track.ID+"/delete", nil); r.StatusCode != http.StatusSeeOther {
		t.Errorf("audio delete: %d", r.StatusCode)
	}

	// audit, and no transcode job for any of it
	for _, a := range []string{"track.subtitle_add", "track.subtitle_update", "track.subtitle_replace", "track.subtitle_delete",
		"track.audio_add", "track.audio_update", "track.audio_delete"} {
		if !contains(f.e.auditActions(), a) {
			t.Errorf("no audit entry %s", a)
		}
	}
	var tenantOK bool
	_ = f.e.pool.QueryRow(ctx, `SELECT bool_and(tenant_id = $1) FROM admin_audit_log WHERE action LIKE 'track.%'`, f.tA.ID).Scan(&tenantOK)
	if !tenantOK {
		t.Error("track audit entries without tenant A")
	}
	f.e.jobs.mu.Lock()
	jobs := strings.Join(f.e.jobs.jobs, ",")
	f.e.jobs.mu.Unlock()
	if strings.Contains(jobs, "transcode:"+f.videoA.ID) {
		t.Errorf("track changes enqueued a transcode: %s", jobs)
	}
}
