package kinescopecompat_test

import (
	"net/http"
	"strings"
	"testing"

	"media-service/internal/kinescopecompat/contracttest"
)

// pendingOps are contract operations served by hosts implemented in later parts of Phase 14;
// the list must shrink to empty by the end of the phase (TestContractCoverage).
var pendingOps = []string{
	// uploader host (Part 4)
	"uploadInit", "uploadSendFile", "uploadTusHead", "uploadTusPatch", "uploadVideo", "uploadPosterByURL",
	// player host (Part 5)
	"embedPage", "playPage", "stableHLSLink", "posterJPEG", "posterWebP", "posterSized", "iframeAPIScript",
}

// covered collects the operations exercised by TestContractAPIHost.
var covered = map[string]bool{}

func (e *env) op(opID string, params map[string]string, r resp, want int) resp {
	e.t.Helper()
	covered[opID] = true
	e.check(opID, params, r, want)
	return r
}

// TestContractAPIHost calls every API-host operation of docs/kinescope-compat/kinescope-compat.yaml
// with realistic data and validates status, headers and body against the contract.
func TestContractAPIHost(t *testing.T) {
	e := newEnv(t)
	a := e.tenant("Alpha")
	tok := a.token
	ready := e.readyVideo(a.ID, "Dars 1", nil)
	e.stateVideo(a.ID, "Yuklanmoqda", "uploading", false, nil)
	P := func(kv ...string) map[string]string {
		m := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}

	// ---- projects
	r := e.op("createProject", nil, e.call("POST", "/v1/projects", tok, map[string]any{
		"name": "Robototexnika", "privacy_type": "custom", "privacy_domains": []string{"lms.alpha.uz"}}), 200)
	proj := r.data(t)["id"].(string)
	e.op("createProject", nil, e.call("POST", "/v1/projects", tok, map[string]any{"name": "x"}), 400)
	e.op("createProject", nil, e.call("POST", "/v1/projects", tok, map[string]any{
		"name": "Live", "privacy_type": "anywhere", "privacy_domains": []string{}, "catalog_type": "live"}), 501)
	r = e.op("listProjects", nil, e.call("GET", "/v1/projects?per_page=10&order=name.asc", tok, nil), 200)
	if n := len(r.list(t)); n != 2 { // Default + Robototexnika
		t.Fatalf("projects: %d", n)
	}
	e.op("listProjects", nil, e.call("GET", "/v1/projects?order=name.DESC", tok, nil), 400)
	e.op("getProject", P("project_id", proj), e.call("GET", "/v1/projects/"+proj, tok, nil), 200)
	e.op("getProject", P("project_id", "x"), e.call("GET", "/v1/projects/not-an-id", tok, nil), 400)
	e.op("updateProject", P("project_id", proj), e.call("PUT", "/v1/projects/"+proj, tok, map[string]any{"name": "Robototexnika 1"}), 200)

	// ---- folders
	r = e.op("createFolder", P("project_id", proj), e.call("POST", "/v1/projects/"+proj+"/folders", tok, map[string]any{"name": "1-modul"}), 200)
	fold := r.data(t)["id"].(string)
	if r.data(t)["parent_id"] != nil || r.data(t)["project_id"] != proj {
		t.Errorf("top-level folder: %s", r.Body)
	}
	r = e.op("createFolder", P("project_id", proj), e.call("POST", "/v1/projects/"+proj+"/folders", tok, map[string]any{"name": "1-dars", "parent_id": fold}), 200)
	sub := r.data(t)["id"].(string)
	e.op("listFolders", P("project_id", proj), e.call("GET", "/v1/projects/"+proj+"/folders?order=created_at.desc", tok, nil), 200)
	e.op("getFolder", P("project_id", proj, "folder_id", fold), e.call("GET", "/v1/projects/"+proj+"/folders/"+fold, tok, nil), 200)
	e.op("updateFolder", P("project_id", proj, "folder_id", sub), e.call("PUT", "/v1/projects/"+proj+"/folders/"+sub, tok, map[string]any{"name": "1-dars (yangi)"}), 200)

	// ---- videos
	e.op("listVideos", nil, e.call("GET", "/v1/videos?page=1&per_page=1&order=created_at.desc,title.asc", tok, nil), 200)
	e.op("listVideos", nil, e.call("GET", "/v1/videos?status[]=done&q=dars", tok, nil), 200)
	e.op("listVideos", nil, e.call("GET", "/v1/videos?page=0", tok, nil), 400)
	r = e.op("getVideo", P("video_id", ready.ID), e.call("GET", "/v1/videos/"+ready.ID, tok, nil), 200)
	d := r.data(t)
	if d["status"] != "done" || d["play_link"] != playerBase+"/"+ready.ID || !strings.HasPrefix(d["hls_link"].(string), mediaBase+"/hls/") {
		t.Errorf("video: %s", r.Body)
	}
	e.op("getVideo", P("video_id", "x"), e.call("GET", "/v1/videos/00000000-0000-4000-8000-000000000000", tok, nil), 404)
	e.op("updateVideo", P("video_id", ready.ID), e.call("PATCH", "/v1/videos/"+ready.ID, tok, map[string]any{
		"title": "Dars 1: kirish", "description": "Birinchi dars", "tags": []string{"kirish"}}), 200)
	e.op("updateVideo", P("video_id", ready.ID), e.call("PATCH", "/v1/videos/"+ready.ID, tok, map[string]any{"privacy_type": "everywhere"}), 400)
	r = e.op("moveVideo", P("video_id", ready.ID), e.call("PUT", "/v1/videos/"+ready.ID+"/move", tok, map[string]any{"project_id": proj, "folder_id": sub}), 200)
	if r.data(t)["project_id"] != proj || r.data(t)["folder_id"] != sub {
		t.Errorf("moved video: %s", r.Body)
	}

	// ---- subtitles
	body, ct := subtitleForm("ru", "Русский", "1\n00:00:01,000 --> 00:00:03,000\nПривет\n")
	r = e.op("addSubtitle", P("video_id", ready.ID), e.call("POST", "/v1/videos/"+ready.ID+"/subtitles", tok, body, ct), 200)
	ru := r.data(t)["id"].(string)
	if u := r.data(t)["url"].(string); !strings.Contains(u, "/subs/") || !strings.HasSuffix(u, "/all.vtt") {
		t.Errorf("subtitle url %q", u)
	}
	bad, ct2 := subtitleForm("ru", "Bad", "this is not a subtitle file")
	e.op("addSubtitle", P("video_id", ready.ID), e.call("POST", "/v1/videos/"+ready.ID+"/subtitles", tok, bad, ct2), 400)
	r = e.op("listSubtitles", P("video_id", ready.ID), e.call("GET", "/v1/videos/"+ready.ID+"/subtitles", tok, nil), 200)
	subs := r.list(t)
	if len(subs) != 2 {
		t.Fatalf("subtitles: %s", r.Body)
	}
	uz := subs[0].(map[string]any)["id"].(string)
	e.op("getSubtitle", P("video_id", ready.ID, "subtitle_id", ru), e.call("GET", "/v1/videos/"+ready.ID+"/subtitles/"+ru, tok, nil), 200)
	e.op("updateSubtitle", P("video_id", ready.ID, "subtitle_id", ru), e.call("PATCH", "/v1/videos/"+ready.ID+"/subtitles/"+ru, tok,
		map[string]any{"description": "Русские субтитры"}), 200)
	r = e.op("reorderSubtitles", P("video_id", ready.ID), e.call("PATCH", "/v1/videos/"+ready.ID+"/subtitles/reorder", tok, []string{ru, uz}), 200)
	if first := r.list(t)[0].(map[string]any)["id"]; first != ru {
		t.Errorf("reorder: first is %v", first)
	}
	e.op("reorderSubtitles", P("video_id", ready.ID), e.call("PATCH", "/v1/videos/"+ready.ID+"/subtitles/reorder", tok, []string{ru}), 400)

	// ---- posters
	r = e.op("listPosters", P("video_id", ready.ID), e.call("GET", "/v1/videos/"+ready.ID+"/posters", tok, nil), 200)
	auto := r.list(t)[0].(map[string]any)["id"].(string)
	r = e.op("createPosterByTime", P("video_id", ready.ID), e.call("POST", "/v1/videos/"+ready.ID+"/posters", tok, map[string]any{"from_time": 2.5}), 200)
	frame := r.data(t)["id"].(string)
	if r.data(t)["status"] != "processing" {
		t.Errorf("new poster: %s", r.Body)
	}
	e.op("createPosterByTime", P("video_id", ready.ID), e.call("POST", "/v1/videos/"+ready.ID+"/posters", tok, map[string]any{"from_time": 99}), 400)
	e.op("getPoster", P("video_id", ready.ID, "poster_id", frame), e.call("GET", "/v1/videos/"+ready.ID+"/posters/"+frame, tok, nil), 200)
	e.op("setActivePoster", P("video_id", ready.ID, "poster_id", frame), e.call("POST", "/v1/videos/"+ready.ID+"/posters/"+frame+"/active", tok, nil), 409)
	e.op("setActivePoster", P("video_id", ready.ID, "poster_id", auto), e.call("POST", "/v1/videos/"+ready.ID+"/posters/"+auto+"/active", tok, nil), 200)
	e.op("deletePoster", P("video_id", ready.ID, "poster_id", frame), e.call("DELETE", "/v1/videos/"+ready.ID+"/posters/"+frame, tok, nil), 200)

	// ---- privacy domains
	r = e.op("createPrivacyDomain", nil, e.call("POST", "/v1/privacy-domains", tok, map[string]any{"domain": "school.example.uz"}), 200)
	dom := r.data(t)["id"].(string)
	e.op("createPrivacyDomain", nil, e.call("POST", "/v1/privacy-domains", tok, map[string]any{"domain": "school.example.uz"}), 400)
	e.op("createPrivacyDomain", nil, e.call("POST", "/v1/privacy-domains", tok, map[string]any{"domain": "https://bad/path"}), 400)
	r = e.op("listPrivacyDomains", nil, e.call("GET", "/v1/privacy-domains?offset=0&limit=10", tok, nil), 200)
	if n := len(r.list(t)); n != 2 {
		t.Errorf("privacy domains: %s", r.Body)
	}
	r = e.op("updatePrivacyDomain", P("domain_id", dom), e.call("PUT", "/v1/privacy-domains/"+dom, tok, map[string]any{"archived": true}), 200)
	if r.data(t)["archived_at"] == nil {
		t.Errorf("archive: %s", r.Body)
	}
	e.op("deletePrivacyDomain", P("domain_id", dom), e.call("DELETE", "/v1/privacy-domains/"+dom, tok, nil), 200)

	// ---- webhooks
	r = e.op("createWebhook", nil, e.call("POST", "/v1/webhooks", tok, map[string]any{"name": "lms", "endpoint": "https://lms.alpha.uz/hooks/kinescope",
		"login": "kinescope", "password": "s3cret-pass", "events": []string{"media.update.status"}}), 200)
	hook := r.data(t)["id"].(string)
	if r.data(t)["password"] != "<REDACTED>" || len(r.data(t)["secret"].(string)) < 32 || strings.Contains(string(r.Body), "s3cret-pass") {
		t.Errorf("webhook create: %s", r.Body)
	}
	e.op("createWebhook", nil, e.call("POST", "/v1/webhooks", tok, map[string]any{"endpoint": "https://lms.alpha.uz/h", "events": []string{"live.created"}}), 400)
	e.op("createWebhook", nil, e.call("POST", "/v1/webhooks", tok, map[string]any{"endpoint": "ftp://lms.alpha.uz/h", "events": []string{"media.update.status"}}), 400)
	r = e.op("listWebhooks", nil, e.call("GET", "/v1/webhooks", tok, nil), 200)
	if strings.Contains(string(r.Body), "s3cret-pass") || strings.Contains(string(r.Body), `"secret"`) {
		t.Errorf("list leaks credentials: %s", r.Body)
	}
	e.op("updateWebhook", P("webhook_id", hook), e.call("PUT", "/v1/webhooks/"+hook, tok, map[string]any{"name": "lms-prod"}), 200)
	e.op("deleteWebhook", P("webhook_id", hook), e.call("DELETE", "/v1/webhooks/"+hook, tok, nil), 200)

	// ---- deletions (D5: non-empty → 409, nothing deleted)
	e.op("deleteFolder", P("project_id", proj, "folder_id", fold), e.call("DELETE", "/v1/projects/"+proj+"/folders/"+fold, tok, nil), 409)
	e.op("deleteProject", P("project_id", proj), e.call("DELETE", "/v1/projects/"+proj, tok, nil), 409)
	e.op("deleteSubtitle", P("video_id", ready.ID, "subtitle_id", ru), e.call("DELETE", "/v1/videos/"+ready.ID+"/subtitles/"+ru, tok, nil), 200)
	e.op("deleteVideo", P("video_id", ready.ID), e.call("DELETE", "/v1/videos/"+ready.ID, tok, nil), 200)
	e.op("deleteFolder", P("project_id", proj, "folder_id", sub), e.call("DELETE", "/v1/projects/"+proj+"/folders/"+sub, tok, nil), 200)
	e.op("deleteFolder", P("project_id", proj, "folder_id", fold), e.call("DELETE", "/v1/projects/"+proj+"/folders/"+fold, tok, nil), 200)
	e.op("deleteProject", P("project_id", proj), e.call("DELETE", "/v1/projects/"+proj, tok, nil), 200)
	e.op("getVideo", P("video_id", ready.ID), e.call("GET", "/v1/videos/"+ready.ID, tok, nil), 404)
}

// TestContractCoverage: every API-host operation of the contract is exercised (run after
// TestContractAPIHost in the same package run), and the rest are explicitly pending.
func TestContractCoverage(t *testing.T) {
	if len(covered) == 0 {
		t.Skip("run together with TestContractAPIHost")
	}
	spec := contracttest.MustLoad(t)
	var ids []string
	for id := range covered {
		ids = append(ids, id)
	}
	uncovered, unknown := spec.Missing(append(ids, pendingOps...))
	if len(uncovered) > 0 || len(unknown) > 0 {
		t.Fatalf("operations without a contract test: %v; unknown operation ids: %v", uncovered, unknown)
	}
	for _, p := range pendingOps {
		if covered[p] {
			t.Errorf("%s is covered now: remove it from pendingOps", p)
		}
	}
}

// TestContractOutOfScope: every x-out-of-scope entry of the API host answers 501 / 501501.
func TestContractOutOfScope(t *testing.T) {
	e := newEnv(t)
	a := e.tenant("Alpha")
	list, err := e.spec.OutOfScope()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, o := range list {
		if o.Host != "api" {
			continue
		}
		n++
		path := strings.NewReplacer("{video_id}", "0b9f6e0e-8c1a-4d55-9e1d-2a7c3f6b8d10", "{subtitle_id}", "1b9f6e0e-8c1a-4d55-9e1d-2a7c3f6b8d10",
			"{id}", "2b9f6e0e-8c1a-4d55-9e1d-2a7c3f6b8d10").Replace(o.Path)
		r := e.call(o.Method, path, a.token, nil)
		if r.Status != http.StatusNotImplemented || r.errCode(t) != 501501 || !strings.Contains(string(r.Body), "not supported") {
			t.Errorf("%s %s (%s): %d %s", o.Method, path, o.Feature, r.Status, r.Body)
		}
		if err := e.spec.ValidateSchema("ErrorEnvelope", r.Body); err != nil {
			t.Errorf("%s %s: %v", o.Method, path, err)
		}
	}
	if n < 20 {
		t.Fatalf("only %d out-of-scope API entries", n)
	}
	// unknown paths are a plain 404 / 400404
	if r := e.call("GET", "/v1/nonexistent", a.token, nil); r.Status != 404 || r.errCode(t) != 400404 {
		t.Errorf("unknown path: %d %s", r.Status, r.Body)
	}
}
