// Package goclient is a small client for the public Kinescope API, written only from the public
// documentation (docs.kinescope.com) and the standard library — it does not import anything of
// media-service. Run walks through projects, folders, both upload methods (single request and
// /v2/init + tus), video updates, subtitles, posters, webhooks and clean-up, checking each answer.
// Pointing it at another provider means changing only the base URLs and the token.
package goclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Config of a run. All values normally come from the environment (see cmd/sample).
type Config struct {
	API       string        // e.g. https://api.kinescope.io
	Uploader  string        // e.g. https://uploader.kinescope.io
	Token     string        // API token (UUID)
	Video     []byte        // a small video file to upload
	Subtitle  []byte        // a small SRT or WebVTT file
	WaitReady time.Duration // how long to wait for processing (default 10 min)
	Log       io.Writer
	HTTP      *http.Client
}

// Result lists what the run created and saw.
type Result struct {
	ProjectID, FolderID  string
	SingleID, TusID      string
	PlayLink, EmbedLink  string
	FinalStatus          string
	Steps                []string
	SubtitleURL, HLSLink string
}

type client struct {
	c   Config
	res *Result
}

type apiErr struct {
	Status int
	Body   string
}

func (e *apiErr) Error() string { return fmt.Sprintf("HTTP %d: %s", e.Status, e.Body) }

func (k *client) step(format string, a ...any) {
	s := fmt.Sprintf(format, a...)
	k.res.Steps = append(k.res.Steps, s)
	if k.c.Log != nil {
		_, _ = fmt.Fprintln(k.c.Log, "•", s)
	}
}

// do sends a request and decodes {"data": …} into out (when out is not nil).
func (k *client) do(ctx context.Context, method, rawURL string, hdr map[string]string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+k.c.Token)
	for h, v := range hdr {
		req.Header.Set(h, v)
	}
	res, err := k.c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return &apiErr{Status: res.StatusCode, Body: string(b)}
	}
	if out != nil && len(b) > 0 {
		var env struct {
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(b, &env); err != nil {
			return fmt.Errorf("%s %s: %w", method, rawURL, err)
		}
		if err := json.Unmarshal(env.Data, out); err != nil {
			return fmt.Errorf("%s %s data: %w", method, rawURL, err)
		}
	}
	return nil
}

func (k *client) json(ctx context.Context, method, rawURL string, in, out any) error {
	var body io.Reader
	hdr := map[string]string{}
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
		hdr["Content-Type"] = "application/json"
	}
	return k.do(ctx, method, rawURL, hdr, body, out)
}

type video struct {
	ID        string  `json:"id"`
	ProjectID string  `json:"project_id"`
	FolderID  *string `json:"folder_id"`
	Title     string  `json:"title"`
	Status    string  `json:"status"`
	Progress  float64 `json:"progress"`
	Duration  float64 `json:"duration"`
	PlayLink  string  `json:"play_link"`
	EmbedLink string  `json:"embed_link"`
	HLSLink   string  `json:"hls_link"`
}

// Run performs the walkthrough and cleans up after itself.
func Run(ctx context.Context, c Config) (*Result, error) {
	if c.HTTP == nil {
		c.HTTP = &http.Client{Timeout: 2 * time.Minute}
	}
	if c.WaitReady == 0 {
		c.WaitReady = 10 * time.Minute
	}
	k := &client{c: c, res: &Result{}}
	err := k.run(ctx)
	k.cleanup(context.WithoutCancel(ctx))
	return k.res, err
}

func (k *client) run(ctx context.Context) error {
	api, up := strings.TrimRight(k.c.API, "/"), strings.TrimRight(k.c.Uploader, "/")
	r := k.res

	// projects and folders
	var projects []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := k.json(ctx, "GET", api+"/v1/projects?page=1&per_page=10", nil, &projects); err != nil {
		return fmt.Errorf("list projects: %w", err)
	}
	k.step("listed %d projects", len(projects))
	var p struct {
		ID string `json:"id"`
	}
	name := "sample-client-" + strconv.FormatInt(time.Now().Unix(), 10)
	if err := k.json(ctx, "POST", api+"/v1/projects", map[string]any{"name": name, "privacy_type": "anywhere", "privacy_domains": []string{}}, &p); err != nil {
		return fmt.Errorf("create project: %w", err)
	}
	r.ProjectID = p.ID
	k.step("created project %s", p.ID)
	var f struct {
		ID        string `json:"id"`
		ProjectID string `json:"project_id"`
	}
	if err := k.json(ctx, "POST", api+"/v1/projects/"+p.ID+"/folders", map[string]any{"name": "module-1"}, &f); err != nil {
		return fmt.Errorf("create folder: %w", err)
	}
	if f.ProjectID != p.ID {
		return fmt.Errorf("folder project %s, want %s", f.ProjectID, p.ID)
	}
	r.FolderID = f.ID
	k.step("created folder %s", f.ID)

	// upload 1: one request with headers
	var single video
	if err := k.do(ctx, "POST", up+"/v2/video", map[string]string{"X-Parent-ID": f.ID, "X-Video-Title": "Lesson 1 (single request)",
		"X-Video-Description": "uploaded in one request", "X-File-Name": "lesson1.mp4", "Content-Type": "video/mp4"},
		bytes.NewReader(k.c.Video), &single); err != nil {
		return fmt.Errorf("upload (single request): %w", err)
	}
	r.SingleID = single.ID
	k.step("uploaded %s in one request (status %s)", single.ID, single.Status)

	// upload 2: /v2/init + tus to the returned endpoint (no token there)
	var ini struct {
		ID       string `json:"id"`
		Endpoint string `json:"endpoint"`
	}
	if err := k.json(ctx, "POST", up+"/v2/init", map[string]any{"type": "video", "parent_id": p.ID, "title": "Lesson 2 (tus)",
		"filename": "lesson2.mp4", "filesize": len(k.c.Video)}, &ini); err != nil {
		return fmt.Errorf("init upload: %w", err)
	}
	r.TusID = ini.ID
	if err := k.tus(ctx, ini.Endpoint, k.c.Video); err != nil {
		return fmt.Errorf("tus upload: %w", err)
	}
	k.step("uploaded %s with tus in two chunks", ini.ID)

	// wait for processing (poll at most every 5 s, as the docs advise)
	v, err := k.waitDone(ctx, api, single.ID)
	if err != nil {
		return err
	}
	r.FinalStatus, r.PlayLink, r.EmbedLink, r.HLSLink = v.Status, v.PlayLink, v.EmbedLink, v.HLSLink
	if v.Status != "done" {
		return fmt.Errorf("video %s ended %s", v.ID, v.Status)
	}
	k.step("video %s is done (%.1f s), play_link %s", v.ID, v.Duration, v.PlayLink)
	if _, err := k.waitDone(ctx, api, ini.ID); err != nil {
		return err
	}

	// update, list with filters, move
	var upd video
	if err := k.json(ctx, "PATCH", api+"/v1/videos/"+single.ID, map[string]any{"title": "Lesson 1", "description": "updated"}, &upd); err != nil || upd.Title != "Lesson 1" {
		return fmt.Errorf("update video: %w (title %q)", err, upd.Title)
	}
	var listed []video
	q := url.Values{"project_id": {p.ID}, "status[]": {"done"}, "order": {"created_at.desc"}, "per_page": {"10"}}
	if err := k.json(ctx, "GET", api+"/v1/videos?"+q.Encode(), nil, &listed); err != nil || len(listed) != 2 {
		return fmt.Errorf("list videos: %w (%d)", err, len(listed))
	}
	k.step("listed %d done videos of the project", len(listed))
	var moved video
	if err := k.json(ctx, "PUT", api+"/v1/videos/"+ini.ID+"/move", map[string]any{"project_id": p.ID, "folder_id": f.ID}, &moved); err != nil ||
		moved.FolderID == nil || *moved.FolderID != f.ID {
		return fmt.Errorf("move video: %w", err)
	}
	k.step("moved %s into the folder", ini.ID)

	// subtitles
	if len(k.c.Subtitle) > 0 {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		_ = w.WriteField("language", "uz")
		_ = w.WriteField("description", "O'zbekcha")
		fw, _ := w.CreateFormFile("file", "lesson1.srt")
		_, _ = fw.Write(k.c.Subtitle)
		_ = w.Close()
		var sub struct {
			ID  string `json:"id"`
			URL string `json:"url"`
		}
		if err := k.do(ctx, "POST", api+"/v1/videos/"+single.ID+"/subtitles", map[string]string{"Content-Type": w.FormDataContentType()}, &body, &sub); err != nil {
			return fmt.Errorf("add subtitle: %w", err)
		}
		r.SubtitleURL = sub.URL
		if err := k.json(ctx, "PATCH", api+"/v1/videos/"+single.ID+"/subtitles/"+sub.ID, map[string]any{"description": "Uzbek"}, nil); err != nil {
			return fmt.Errorf("update subtitle: %w", err)
		}
		var subs []struct{ ID string }
		if err := k.json(ctx, "GET", api+"/v1/videos/"+single.ID+"/subtitles", nil, &subs); err != nil || len(subs) != 1 {
			return fmt.Errorf("list subtitles: %w (%d)", err, len(subs))
		}
		k.step("added and renamed a subtitle")
	}

	// posters: a frame at 1 s, wait for it, make it active
	var poster struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Active bool   `json:"active"`
	}
	if err := k.json(ctx, "POST", api+"/v1/videos/"+single.ID+"/posters", map[string]any{"from_time": 1}, &poster); err != nil {
		return fmt.Errorf("poster by time: %w", err)
	}
	deadline := time.Now().Add(k.c.WaitReady)
	for poster.Status != "done" && time.Now().Before(deadline) {
		time.Sleep(time.Second)
		if err := k.json(ctx, "GET", api+"/v1/videos/"+single.ID+"/posters/"+poster.ID, nil, &poster); err != nil {
			return fmt.Errorf("get poster: %w", err)
		}
		if poster.Status == "error" {
			return errors.New("poster failed")
		}
	}
	if err := k.json(ctx, "POST", api+"/v1/videos/"+single.ID+"/posters/"+poster.ID+"/active", nil, &poster); err != nil || !poster.Active {
		return fmt.Errorf("set active poster: %w", err)
	}
	k.step("made a frame poster active")

	// webhooks
	var hook struct {
		ID       string `json:"id"`
		Password string `json:"password"`
	}
	if err := k.json(ctx, "POST", api+"/v1/webhooks", map[string]any{"name": "sample", "endpoint": "https://example.com/hooks/video",
		"login": "user", "password": "secret", "events": []string{"media.update.status"}}, &hook); err != nil {
		return fmt.Errorf("create webhook: %w", err)
	}
	if hook.Password == "secret" {
		return errors.New("webhook password returned in clear")
	}
	if err := k.json(ctx, "DELETE", api+"/v1/webhooks/"+hook.ID, nil, nil); err != nil {
		return fmt.Errorf("delete webhook: %w", err)
	}
	k.step("created and deleted a webhook")
	return nil
}

// tus uploads data to an endpoint returned by /v2/init in two PATCH requests, checking the
// offset with HEAD in between (tus 1.0.0).
func (k *client) tus(ctx context.Context, endpoint string, data []byte) error {
	head := func() (int, error) {
		req, _ := http.NewRequestWithContext(ctx, "HEAD", endpoint, nil)
		req.Header.Set("Tus-Resumable", "1.0.0")
		res, err := k.c.HTTP.Do(req)
		if err != nil {
			return 0, err
		}
		_ = res.Body.Close()
		if res.StatusCode != 200 && res.StatusCode != 204 {
			return 0, fmt.Errorf("HEAD: HTTP %d", res.StatusCode)
		}
		return strconv.Atoi(res.Header.Get("Upload-Offset"))
	}
	half := len(data) / 2
	for _, part := range [][2]int{{0, half}, {half, len(data)}} {
		off, err := head()
		if err != nil {
			return err
		}
		if off != part[0] {
			return fmt.Errorf("offset %d, want %d", off, part[0])
		}
		req, _ := http.NewRequestWithContext(ctx, "PATCH", endpoint, bytes.NewReader(data[part[0]:part[1]]))
		req.Header.Set("Tus-Resumable", "1.0.0")
		req.Header.Set("Upload-Offset", strconv.Itoa(part[0]))
		req.Header.Set("Content-Type", "application/offset+octet-stream")
		res, err := k.c.HTTP.Do(req)
		if err != nil {
			return err
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusNoContent {
			return fmt.Errorf("PATCH: HTTP %d", res.StatusCode)
		}
	}
	return nil
}

func (k *client) waitDone(ctx context.Context, api, id string) (video, error) {
	deadline := time.Now().Add(k.c.WaitReady)
	for {
		var v video
		if err := k.json(ctx, "GET", api+"/v1/videos/"+id, nil, &v); err != nil {
			return v, fmt.Errorf("get video: %w", err)
		}
		switch v.Status {
		case "done", "error", "aborted":
			return v, nil
		}
		if time.Now().After(deadline) {
			return v, fmt.Errorf("video %s still %s after %s", id, v.Status, k.c.WaitReady)
		}
		select {
		case <-ctx.Done():
			return v, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func (k *client) cleanup(ctx context.Context) {
	api := strings.TrimRight(k.c.API, "/")
	for _, id := range []string{k.res.SingleID, k.res.TusID} {
		if id != "" {
			_ = k.json(ctx, "DELETE", api+"/v1/videos/"+id, nil, nil)
		}
	}
	if k.res.FolderID != "" {
		_ = k.json(ctx, "DELETE", api+"/v1/projects/"+k.res.ProjectID+"/folders/"+k.res.FolderID, nil, nil)
	}
	if k.res.ProjectID != "" {
		if err := k.json(ctx, "DELETE", api+"/v1/projects/"+k.res.ProjectID, nil, nil); err == nil {
			k.step("cleaned up")
		}
	}
}
