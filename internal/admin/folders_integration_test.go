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
