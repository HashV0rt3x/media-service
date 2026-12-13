package admin_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"media-service/internal/db"
	"media-service/internal/video"
)

func folderByName(t *testing.T, e *env, tenantID string, parent *string, name string) db.Folder {
	t.Helper()
	kids, err := e.q.ListChildFolders(context.Background(), db.ListChildFoldersParams{TenantID: tenantID, ParentID: parent})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range kids {
		if k.Name == name {
			return db.Folder{ID: k.ID, TenantID: k.TenantID, ParentID: k.ParentID, Name: k.Name}
		}
	}
	t.Fatalf("folder %q not found", name)
	return db.Folder{}
}

func TestFolders(t *testing.T) {
	f := newFixture(t)
	e, ctx := f.e, context.Background()
	ed := f.browsers["editor-a"]
	loc := func(r *http.Response) string { return r.Header.Get("Location") }

	// create (tenant from the session), duplicate names, invalid names
	if r, _ := ed.post("/admin/folders", url.Values{"name": {"Course"}}); !strings.Contains(loc(r), "ok.created") {
		t.Fatalf("create: %s", loc(r))
	}
	course := folderByName(t, e, f.tA.ID, nil, "Course")
	if r, _ := ed.post("/admin/folders", url.Values{"name": {"course"}}); !strings.Contains(loc(r), "err.folder_exists") {
		t.Fatalf("case-insensitive duplicate: %s", loc(r))
	}
	for _, bad := range []string{"", "   ", "..", "."} {
		if r, _ := ed.post("/admin/folders", url.Values{"name": {bad}}); !strings.Contains(loc(r), "err.folder_name") {
			t.Errorf("name %q: %s", bad, loc(r))
		}
	}
	ed.post("/admin/folders", url.Values{"name": {"Week 1"}, "parent_id": {course.ID}})
	week := folderByName(t, e, f.tA.ID, &course.ID, "Week 1")
	// rename, move to the root and back, no cycles
	if r, _ := ed.post("/admin/folders/"+week.ID+"/rename", url.Values{"name": {"Week 01"}}); !strings.Contains(loc(r), "ok.saved") {
		t.Fatalf("rename: %s", loc(r))
	}
	ed.post("/admin/folders/"+week.ID+"/move", url.Values{"parent_id": {""}})
	if got, _ := e.q.GetFolder(ctx, week.ID); got.ParentID != nil || got.Name != "Week 01" {
		t.Fatalf("after move to root: %+v", got)
	}
	ed.post("/admin/folders/"+week.ID+"/move", url.Values{"parent_id": {course.ID}})
	if r, _ := ed.post("/admin/folders/"+course.ID+"/move", url.Values{"parent_id": {week.ID}}); !strings.Contains(loc(r), "err.folder_cycle") {
		t.Fatalf("cycle: %s", loc(r))
	}
	if r, _ := ed.post("/admin/folders/"+course.ID+"/move", url.Values{"parent_id": {course.ID}}); !strings.Contains(loc(r), "err.folder_cycle") {
		t.Fatalf("into itself: %s", loc(r))
	}

	// the video page shows the folder path above the title and the folder in the details
	inWeek, _, err := e.videos.CreateIn(ctx, video.CreateParams{TenantID: f.tA.ID, FolderID: &week.ID, Title: "path check"})
	if err != nil {
		t.Fatal(err)
	}
	courseLink := `<a href="/admin/videos?tenant=` + f.tA.ID + `&amp;folder=` + course.ID + `">Course</a>`
	weekLink := `<a href="/admin/videos?tenant=` + f.tA.ID + `&amp;folder=` + week.ID + `">Week 01</a>`
	vp := mustPage(ed, "/admin/videos/"+inWeek.ID)
	crumbs := vp[strings.Index(vp, `<nav class="crumbs"`):strings.Index(vp, "<h1")]
	if c, w := strings.Index(crumbs, courseLink), strings.Index(crumbs, weekLink); c < 0 || w < c {
		t.Errorf("folder path: %s", crumbs)
	}
	if !strings.Contains(vp[strings.Index(vp, `class="vd-kv"`):], weekLink) {
		t.Error("details do not link the folder")
	}
	// platform admins also get the tenant in the path
	vp = mustPage(f.browsers["platform"], "/admin/videos/"+inWeek.ID)
	crumbs = vp[strings.Index(vp, `<nav class="crumbs"`):strings.Index(vp, "<h1")]
	if t1, c := strings.Index(crumbs, `<a href="/admin/videos?tenant=`+f.tA.ID+`">`+f.tA.Name+`</a>`), strings.Index(crumbs, courseLink); t1 < 0 || c < t1 {
		t.Errorf("platform folder path: %s", crumbs)
	}

	// folder upload: nested paths, idempotent, depth limit
	csrfTok := formCSRF(mustPage(ed, "/admin/account"))
	ensure := func(body string) (int, map[string]string) {
		r, b := ed.doJSON("/admin/upload/folders", body, csrfTok)
		var out struct{ Folders map[string]string }
		_ = json.Unmarshal([]byte(b), &out)
		return r.StatusCode, out.Folders
	}
	code, m1 := ensure(`{"parent_id":"` + course.ID + `","paths":["Week 2/Lab","Week 2","Extra/A/B"]}`)
	if code != http.StatusOK || m1["Week 2/Lab"] == "" || m1["Week 2"] == "" || m1["Extra/A/B"] == "" {
		t.Fatalf("ensure: %d %v", code, m1)
	}
	_, m2 := ensure(`{"parent_id":"` + course.ID + `","paths":["Week 2/Lab"]}`)
	if m2["Week 2/Lab"] != m1["Week 2/Lab"] {
		t.Fatal("ensure is not idempotent")
	}
	if lab, _ := e.q.GetFolder(ctx, m1["Week 2/Lab"]); lab.ParentID == nil || *lab.ParentID != m1["Week 2"] {
		t.Fatal("structure not preserved")
	}
	deep := make([]string, 19) // course is level 1: 1 + 19 = 20 levels allowed
	for i := range deep {
		deep[i] = "d"
	}
	if code, _ := ensure(`{"parent_id":"` + course.ID + `","paths":["` + strings.Join(deep, "/") + `"]}`); code != http.StatusOK {
		t.Fatalf("20 levels: %d", code)
	}
	if code, _ := ensure(`{"parent_id":"` + course.ID + `","paths":["` + strings.Join(append(deep, "d"), "/") + `"]}`); code != http.StatusBadRequest {
		t.Fatalf("21 levels: %d", code)
	}
	if code, _ := ensure(`{"parent_id":"` + course.ID + `","paths":["a//b"]}`); code != http.StatusBadRequest {
		t.Fatalf("empty segment: %d", code)
	}

	// uploads into a folder: title = file name without extension; duplicates
	create := func(form url.Values) (int, map[string]any) {
		r, b := ed.do(http.MethodPost, "/admin/upload/create", form, map[string]string{"X-CSRF-Token": csrfTok})
		var out map[string]any
		_ = json.Unmarshal([]byte(b), &out)
		return r.StatusCode, out
	}
	lab := m1["Week 2/Lab"]
	code, first := create(url.Values{"folder_id": {lab}, "filename": {"Lesson 1.final.mp4"}, "size": {"100"}})
	if code != http.StatusCreated || first["title"] != "Lesson 1.final" {
		t.Fatalf("create in folder: %d %v", code, first)
	}
	if v, _ := e.videos.GetAny(ctx, first["video_id"].(string)); v.FolderID == nil || *v.FolderID != lab || v.TenantID != f.tA.ID {
		t.Fatalf("video not in folder: %+v", v)
	}
	if code, out := create(url.Values{"folder_id": {lab}, "filename": {"Lesson 1.final.mov"}, "size": {"100"}}); code != http.StatusConflict || out["duplicate"] != true {
		t.Fatalf("duplicate: %d %v", code, out)
	}
	if _, out := create(url.Values{"folder_id": {lab}, "filename": {"Lesson 1.final.mp4"}, "size": {"100"}, "on_duplicate": {"keep"}}); out["title"] != "Lesson 1.final (2)" {
		t.Fatalf("keep both: %v", out)
	}
	if _, out := create(url.Values{"folder_id": {lab}, "filename": {"Lesson 1.final.mp4"}, "size": {"100"}, "on_duplicate": {"keep"}}); out["title"] != "Lesson 1.final (3)" {
		t.Fatalf("keep both again: %v", out)
	}
	code, repl := create(url.Values{"folder_id": {lab}, "filename": {"Lesson 1.final.mp4"}, "size": {"100"}, "on_duplicate": {"replace"}})
	if code != http.StatusCreated {
		t.Fatalf("replace: %d", code)
	}
	if v, _ := e.videos.GetAny(ctx, first["video_id"].(string)); v.DeletedAt == nil {
		t.Fatal("replaced video not deleted")
	}
	// the same name in another folder is not a duplicate
	if code, _ := create(url.Values{"folder_id": {m1["Week 2"]}, "filename": {"Lesson 1.final.mp4"}, "size": {"100"}}); code != http.StatusCreated {
		t.Fatalf("same name elsewhere: %d", code)
	}

	// browsing shows the folder's own videos and subfolders only
	_, page := ed.get("/admin/videos?folder=" + m1["Week 2"])
	if !strings.Contains(page, ">Lab<") || !strings.Contains(page, "Lesson 1.final") || strings.Contains(page, "video-of-alpha") {
		t.Fatal("folder view content wrong")
	}
	_, page = ed.get("/admin/videos?folder=" + lab)
	if !strings.Contains(page, repl["video_id"].(string)) || strings.Contains(page, first["video_id"].(string)) {
		t.Fatal("lab folder view: replaced/new video")
	}
	// search is flat across folders and names the folder
	if _, page := ed.get("/admin/videos?q=Lesson"); !regexp.MustCompile(`folder=` + lab + `">Lab<`).MatchString(page) {
		t.Fatal("search result without folder link")
	}

	// delete: a non-empty folder needs confirmation; then folders cascade and videos are deleted
	r, _ := ed.post("/admin/folders/"+m1["Week 2"]+"/delete", nil)
	if loc(r) != "/admin/folders/"+m1["Week 2"]+"/delete" {
		t.Fatalf("delete without confirm: %s", loc(r))
	}
	if _, page := ed.get(loc(r)); !strings.Contains(page, `name="confirm" value="1"`) {
		t.Fatal("no confirmation page")
	}
	if _, err := e.q.GetFolder(ctx, m1["Week 2"]); err != nil {
		t.Fatal("folder deleted without confirmation")
	}
	ed.post("/admin/folders/"+m1["Week 2"]+"/delete", url.Values{"confirm": {"1"}})
	if _, err := e.q.GetFolder(ctx, lab); err == nil {
		t.Fatal("subfolder survived")
	}
	if v, _ := e.videos.GetAny(ctx, repl["video_id"].(string)); v.DeletedAt == nil {
		t.Fatal("video in deleted folder not deleted")
	}
	// an empty folder is deleted directly
	ed.post("/admin/folders", url.Values{"name": {"Empty"}})
	empty := folderByName(t, e, f.tA.ID, nil, "Empty")
	ed.post("/admin/folders/"+empty.ID+"/delete", nil)
	if _, err := e.q.GetFolder(ctx, empty.ID); err == nil {
		t.Fatal("empty folder not deleted")
	}
	// audited under the tenant
	rows, _ := e.q.ListAudit(ctx, db.ListAuditParams{Lim: 500, TenantID: &f.tA.ID})
	seen := map[string]bool{}
	for _, row := range rows {
		seen[row.Action] = true
	}
	for _, a := range []string{"folder.create", "folder.rename", "folder.move", "folder.ensure", "folder.delete", "video.upload.create"} {
		if !seen[a] {
			t.Errorf("%s not audited", a)
		}
	}
	// a viewer browses but cannot change anything
	v := f.browsers["viewer-a"]
	if r, _ := v.get("/admin/videos?folder=" + course.ID); r.StatusCode != http.StatusOK {
		t.Fatalf("viewer browse: %d", r.StatusCode)
	}
	if _, page := v.get("/admin/videos?folder=" + course.ID); strings.Contains(page, `action="/admin/folders`) {
		t.Error("viewer sees folder forms")
	}
}

// TestUploadHere: "Upload here" in a folder view opens the upload page with that folder as the
// destination; uploads (files and folder paths) land in it; roles and tenant isolation hold.
func TestUploadHere(t *testing.T) {
	f := newFixture(t)
	e, ctx := f.e, context.Background()
	here := "/admin/upload?tenant=" + f.tA.ID + "&folder=" + f.folderA.ID
	link := `href="/admin/upload?tenant=` + f.tA.ID + `&amp;folder=` + f.folderA.ID + `"`

	// the action is offered to roles that can upload, never to viewers
	for role, want := range map[string]bool{"platform": true, "admin-a": true, "editor-a": true, "viewer-a": false} {
		_, page := f.browsers[role].get("/admin/videos?tenant=" + f.tA.ID + "&folder=" + f.folderA.ID)
		if strings.Contains(page, link) != want {
			t.Errorf("%s: upload-here link shown = %v, want %v", role, !want, want)
		}
	}
	// the upload page preselects the folder and names the destination
	for _, role := range []string{"platform", "admin-a", "editor-a"} {
		r, page := f.browsers[role].get(here)
		if r.StatusCode != http.StatusOK || !strings.Contains(page, `<option value="`+f.folderA.ID+`" selected>`) ||
			!strings.Contains(page, `id="dest-text">alpha / folder-of-alpha<`) {
			t.Errorf("%s: destination not preselected (%d)", role, r.StatusCode)
		}
	}
	// a platform admin's tenant parameter cannot pull the page to another tenant than the folder's
	if _, page := f.browsers["platform"].get("/admin/upload?tenant=" + f.tB.ID + "&folder=" + f.folderA.ID); !strings.Contains(page, `name="tenant" value="`+f.tA.ID+`"`) {
		t.Error("folder's tenant not used")
	}
	// viewers cannot open the upload page at all
	if r, _ := f.browsers["viewer-a"].get(here); r.StatusCode != http.StatusForbidden {
		t.Errorf("viewer upload page: %d", r.StatusCode)
	}
	// cross-tenant or unknown destination folder: 404 (no silent fallback to the root)
	for _, role := range []string{"admin-a", "editor-a"} {
		for _, bad := range []string{f.folderB.ID, "00000000-0000-4000-8000-000000000000", "not-a-uuid"} {
			if r, _ := f.browsers[role].get("/admin/upload?folder=" + bad); r.StatusCode != http.StatusNotFound {
				t.Errorf("%s: destination %s: %d, want 404", role, bad, r.StatusCode)
			}
		}
	}
	if r, _ := f.browsers["admin-b"].get(here); r.StatusCode != http.StatusNotFound {
		t.Errorf("tenant B admin on A's destination: %d, want 404", r.StatusCode)
	}

	// uploading "here": a dropped folder lands below the destination, files inside it
	ed := f.browsers["editor-a"]
	tok := formCSRF(mustPage(ed, "/admin/account"))
	r, body := ed.doJSON("/admin/upload/folders", `{"parent_id":"`+f.folderA.ID+`","paths":["Course/Week 1"]}`, tok)
	var out struct{ Folders map[string]string }
	_ = json.Unmarshal([]byte(body), &out)
	if r.StatusCode != http.StatusOK || out.Folders["Course/Week 1"] == "" {
		t.Fatalf("folder paths under destination: %d %s", r.StatusCode, body)
	}
	course := folderByName(t, e, f.tA.ID, &f.folderA.ID, "Course")
	week := folderByName(t, e, f.tA.ID, &course.ID, "Week 1")
	if week.ID != out.Folders["Course/Week 1"] {
		t.Fatal("structure not preserved under the destination")
	}
	for folder, name := range map[string]string{f.folderA.ID: "top-level.mp4", week.ID: "lesson.mp4"} {
		r, body := ed.do(http.MethodPost, "/admin/upload/create", url.Values{"folder_id": {folder}, "filename": {name}, "size": {"10"}},
			map[string]string{"X-CSRF-Token": tok})
		if r.StatusCode != http.StatusCreated {
			t.Fatalf("create %s: %d %s", name, r.StatusCode, body)
		}
		id := regexp.MustCompile(`"video_id":"([0-9a-f-]{36})"`).FindStringSubmatch(body)[1]
		if v, _ := e.videos.GetAny(ctx, id); v.FolderID == nil || *v.FolderID != folder || v.TenantID != f.tA.ID {
			t.Errorf("%s landed in %v (tenant %s)", name, v.FolderID, v.TenantID)
		}
	}
	// a viewer cannot upload, a forged tenant_id next to the folder changes nothing
	if r, _ := f.browsers["viewer-a"].do(http.MethodPost, "/admin/upload/create", url.Values{"folder_id": {f.folderA.ID}, "filename": {"x.mp4"}, "size": {"10"}},
		map[string]string{"X-CSRF-Token": formCSRF(mustPage(f.browsers["viewer-a"], "/admin/account"))}); r.StatusCode != http.StatusForbidden {
		t.Errorf("viewer upload create: %d", r.StatusCode)
	}
	r, body = f.browsers["platform"].do(http.MethodPost, "/admin/upload/create", url.Values{"tenant_id": {f.tB.ID}, "folder_id": {f.folderA.ID}, "filename": {"p.mp4"}, "size": {"10"}},
		map[string]string{"X-CSRF-Token": formCSRF(mustPage(f.browsers["platform"], "/admin/account"))})
	id := regexp.MustCompile(`"video_id":"([0-9a-f-]{36})"`).FindStringSubmatch(body)
	if r.StatusCode != http.StatusCreated || id == nil {
		t.Fatalf("platform create: %d", r.StatusCode)
	}
	if v, _ := e.videos.GetAny(ctx, id[1]); v.TenantID != f.tA.ID {
		t.Error("video left its folder's tenant")
	}
	// tenant B's admin cannot use A's folder as a destination either way
	b := f.browsers["admin-b"]
	btok := formCSRF(mustPage(b, "/admin/account"))
	if r, _ := b.do(http.MethodPost, "/admin/upload/create", url.Values{"folder_id": {f.folderA.ID}, "filename": {"x.mp4"}, "size": {"10"}},
		map[string]string{"X-CSRF-Token": btok}); r.StatusCode != http.StatusNotFound {
		t.Errorf("B create into A's folder: %d, want 404", r.StatusCode)
	}
	if r, _ := b.doJSON("/admin/upload/folders", `{"parent_id":"`+f.folderA.ID+`","paths":["x"]}`, btok); r.StatusCode != http.StatusNotFound {
		t.Errorf("B folder paths under A's folder: %d, want 404", r.StatusCode)
	}
}

// Cancelling an upload deletes the video only while its upload is unfinished, within scope.
func TestUploadCancel(t *testing.T) {
	f := newFixture(t)
	e, ctx := f.e, context.Background()
	ed := f.browsers["editor-a"]
	tok := formCSRF(mustPage(ed, "/admin/account"))
	hdr := map[string]string{"X-CSRF-Token": tok}
	create := func(name string) string {
		t.Helper()
		r, body := ed.do(http.MethodPost, "/admin/upload/create", url.Values{"folder_id": {f.folderA.ID}, "filename": {name}, "size": {"10"}}, hdr)
		m := regexp.MustCompile(`"video_id":"([0-9a-f-]{36})"`).FindStringSubmatch(body)
		if r.StatusCode != http.StatusCreated || m == nil {
			t.Fatalf("create %s: %d %s", name, r.StatusCode, body)
		}
		return m[1]
	}
	cancel := func(b *browser, id, csrf string) int {
		r, _ := b.do(http.MethodPost, "/admin/upload/cancel", url.Values{"video_id": {id}}, map[string]string{"X-CSRF-Token": csrf})
		return r.StatusCode
	}

	// a started (uploading) upload: other tenants and viewers cannot touch it, the uploader can
	started := create("started.mp4")
	if _, err := e.videos.BeginUpload(ctx, f.tA.ID, started, 10); err != nil {
		t.Fatal(err)
	}
	if c := cancel(f.browsers["admin-b"], started, formCSRF(mustPage(f.browsers["admin-b"], "/admin/account"))); c != http.StatusNotFound {
		t.Errorf("tenant B cancels A's upload: %d, want 404", c)
	}
	if c := cancel(f.browsers["viewer-a"], started, formCSRF(mustPage(f.browsers["viewer-a"], "/admin/account"))); c != http.StatusForbidden {
		t.Errorf("viewer cancels: %d, want 403", c)
	}
	if c := cancel(ed, started, tok); c != http.StatusOK {
		t.Fatalf("cancel: %d", c)
	}
	if v, err := e.videos.GetAny(ctx, started); err == nil && v.DeletedAt == nil {
		t.Error("cancelled video not deleted")
	}
	if c := cancel(ed, started, tok); c != http.StatusNotFound {
		t.Errorf("second cancel: %d, want 404", c)
	}
	// created but never started: also cancellable
	if c := cancel(ed, create("never-started.mp4"), tok); c != http.StatusOK {
		t.Errorf("cancel before the first byte: %d", c)
	}
	// a finished upload is never deleted through cancel
	done := create("done.mp4")
	if _, err := e.videos.BeginUpload(ctx, f.tA.ID, done, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := e.videos.CompleteUpload(ctx, done, 10); err != nil {
		t.Fatal(err)
	}
	if c := cancel(ed, done, tok); c != http.StatusConflict {
		t.Errorf("cancel a finished upload: %d, want 409", c)
	}
	if v, err := e.videos.GetAny(ctx, done); err != nil || v.DeletedAt != nil {
		t.Error("finished video deleted by cancel")
	}
	if c := cancel(ed, "not-a-uuid", tok); c != http.StatusBadRequest {
		t.Errorf("invalid id: %d, want 400", c)
	}
	rows, _ := e.q.ListAudit(ctx, db.ListAuditParams{Lim: 500, TenantID: &f.tA.ID})
	n := 0
	for _, row := range rows {
		if row.Action == "video.upload.cancel" {
			n++
		}
	}
	if n != 2 {
		t.Errorf("%d cancels audited, want 2", n)
	}
}

// adopt=1 hands back a video the same admin created for the same item (folder, title, size)
// whose upload never started — the answer to a create cut off by a reload — and nothing else.
func TestUploadAdopt(t *testing.T) {
	f := newFixture(t)
	e, ctx := f.e, context.Background()
	ed := f.browsers["editor-a"]
	tok := formCSRF(mustPage(ed, "/admin/account"))
	idRe := regexp.MustCompile(`"video_id":"([0-9a-f-]{36})"`)
	create := func(b *browser, csrf, name, size, adopt string) (int, string, string) {
		t.Helper()
		r, body := b.do(http.MethodPost, "/admin/upload/create", url.Values{"folder_id": {f.folderA.ID}, "filename": {name},
			"size": {size}, "adopt": {adopt}}, map[string]string{"X-CSRF-Token": csrf})
		id := ""
		if m := idRe.FindStringSubmatch(body); m != nil {
			id = m[1]
		}
		return r.StatusCode, id, body
	}

	code, first, _ := create(ed, tok, "adopt.mp4", "10", "")
	if code != http.StatusCreated {
		t.Fatalf("create: %d", code)
	}
	if code, _, _ := create(ed, tok, "adopt.mp4", "10", ""); code != http.StatusConflict {
		t.Errorf("same title without adopt: %d, want 409", code)
	}
	code, id, body := create(ed, tok, "adopt.mp4", "10", "1")
	if code != http.StatusCreated || id != first || !strings.Contains(body, `"adopted":true`) || !strings.Contains(body, `"upload_token":"`) {
		t.Fatalf("adopt: %d %s, want the first video %s", code, body, first)
	}
	if code, _, _ := create(ed, tok, "adopt.mp4", "11", "1"); code != http.StatusConflict {
		t.Errorf("adopt with another size: %d, want 409", code)
	}
	// another admin of the same tenant, or another tenant, never gets the video
	adm := f.browsers["admin-a"]
	if code, id, _ := create(adm, formCSRF(mustPage(adm, "/admin/account")), "adopt.mp4", "10", "1"); code != http.StatusConflict || id != "" {
		t.Errorf("other admin adopts: %d %s, want 409", code, id)
	}
	b := f.browsers["admin-b"]
	if code, _, _ := create(b, formCSRF(mustPage(b, "/admin/account")), "adopt.mp4", "10", "1"); code != http.StatusNotFound {
		t.Errorf("tenant B adopts in A's folder: %d, want 404", code)
	}
	// once bytes started arriving the video belongs to that upload: no adoption
	if _, err := e.videos.BeginUpload(ctx, f.tA.ID, first, 10); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := create(ed, tok, "adopt.mp4", "10", "1"); code != http.StatusConflict {
		t.Errorf("adopt a started upload: %d, want 409", code)
	}
	// nothing to adopt: an ordinary create
	code, id, body = create(ed, tok, "fresh.mp4", "10", "1")
	if code != http.StatusCreated || id == "" || id == first || !strings.Contains(body, `"adopted":false`) {
		t.Errorf("adopt without a match: %d %s", code, body)
	}
}
