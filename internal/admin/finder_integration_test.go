package admin_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"media-service/internal/admin"
	"media-service/internal/db"
	"media-service/internal/video"
)

// jsonDo posts a JSON body and decodes the JSON answer.
func (b *browser) jsonDo(path, body, csrf string) (int, map[string]any) {
	b.e.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, b.e.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Test-IP", b.ip)
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		b.e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	return resp.StatusCode, out
}

type finderFixture struct {
	e                      *env
	tA, tB                 db.Tenant
	editor, viewer, adminB *browser
	csrfEd, csrfVi, csrfB  string
}

func newFinderFixture(t *testing.T) *finderFixture {
	t.Helper()
	e := newEnv(t, nil)
	ctx := context.Background()
	mk := func(name string) db.Tenant {
		tn, err := e.q.CreateTenant(ctx, db.CreateTenantParams{Name: name, AllowedDomains: []string{name + ".example.uz"},
			MaxUploadBytes: 1 << 30, MaxDurationSeconds: 3600, StorageQuotaBytes: 1 << 40})
		if err != nil {
			t.Fatal(err)
		}
		return tn
	}
	f := &finderFixture{e: e, tA: mk("alpha"), tB: mk("bravo")}
	e.createUser("ed@a.uz", admin.RoleTenantEditor, &f.tA.ID)
	e.createUser("vi@a.uz", admin.RoleTenantViewer, &f.tA.ID)
	e.createUser("ad@b.uz", admin.RoleTenantAdmin, &f.tB.ID)
	f.editor, f.viewer, f.adminB = e.browser(), e.browser(), e.browser()
	for i, x := range []struct {
		b     *browser
		email string
	}{{f.editor, "ed@a.uz"}, {f.viewer, "vi@a.uz"}, {f.adminB, "ad@b.uz"}} {
		x.b.ip = fmt.Sprintf("198.51.100.%d", 20+i)
		if r := x.b.login(x.email, testPassword); r.StatusCode != http.StatusSeeOther {
			t.Fatalf("login %s: %d", x.email, r.StatusCode)
		}
	}
	f.csrfEd, f.csrfVi, f.csrfB = f.editor.csrf(), f.viewer.csrf(), f.adminB.csrf()
	return f
}

func (f *finderFixture) folder(tn db.Tenant, parent *string, name string) db.Folder {
	f.e.t.Helper()
	fd, err := f.e.q.CreateFolder(context.Background(), db.CreateFolderParams{TenantID: tn.ID, ParentID: parent, Name: name})
	if err != nil {
		f.e.t.Fatal(err)
	}
	return fd
}

func (f *finderFixture) video(tn db.Tenant, folder *string, title string) db.Video {
	f.e.t.Helper()
	size := int64(1000)
	v, _, err := f.e.videos.CreateIn(context.Background(), video.CreateParams{TenantID: tn.ID, FolderID: folder, Title: title, SizeBytes: &size})
	if err != nil {
		f.e.t.Fatal(err)
	}
	return v
}

var (
	rowIDRe  = regexp.MustCompile(`data-kind="(folder|video)" data-id="([0-9a-f-]{36})"`)
	moreURLs = regexp.MustCompile(`hx-get="(/admin/videos/rows\?[^"]+)"`)
)

func rowIDs(page string) (kinds, ids []string) {
	for _, m := range rowIDRe.FindAllStringSubmatch(page, -1) {
		kinds, ids = append(kinds, m[1]), append(ids, m[2])
	}
	return kinds, ids
}

func moreURL(page string) string {
	m := moreURLs.FindStringSubmatch(page)
	if m == nil {
		return ""
	}
	return strings.ReplaceAll(m[1], "&amp;", "&")
}

// TestFinderList: folders first, 200 videos per page, the next pages through the placeholder
// row, the user's sort order, remembered expanded folders, and tenant isolation of the rows.
func TestFinderList(t *testing.T) {
	f := newFinderFixture(t)
	week := f.folder(f.tA, nil, "Week 1")
	lab := f.folder(f.tA, &week.ID, "Lab")
	f.folder(f.tA, nil, "Archive")
	inLab := f.video(f.tA, &lab.ID, "lab-video")
	const n = 450
	for i := range n {
		f.video(f.tA, nil, fmt.Sprintf("lesson %03d", i))
	}
	secret := f.video(f.tB, nil, "bravo-secret")

	resp, page := f.editor.get("/admin/videos?tenant=" + f.tA.ID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("videos page: %d", resp.StatusCode)
	}
	kinds, ids := rowIDs(page)
	if len(kinds) != 202 || kinds[0] != "folder" || kinds[1] != "folder" || kinds[2] != "video" {
		t.Fatalf("first page: %d rows, kinds %v…", len(kinds), kinds[:min(4, len(kinds))])
	}
	if !strings.Contains(page, `role="treegrid"`) || !strings.Contains(page, `aria-level="1"`) {
		t.Fatal("not a tree grid")
	}
	// name order, ascending: Archive before Week 1, lesson 000 first
	if !strings.Contains(page[strings.Index(page, "Archive"):], "Week 1") || !strings.Contains(page, ">lesson 000<") {
		t.Fatal("default sort")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		seen[id] = true
	}
	next := moreURL(page)
	for pages := 1; next != ""; pages++ {
		if pages > 3 {
			t.Fatal("too many pages")
		}
		r, rows := f.editor.do(http.MethodGet, next, nil, map[string]string{"HX-Request": "true"})
		if r.StatusCode != http.StatusOK {
			t.Fatalf("rows %s: %d", next, r.StatusCode)
		}
		if strings.Contains(rows, "<html") {
			t.Fatal("rows answer is a whole page")
		}
		_, more := rowIDs(rows)
		for _, id := range more {
			if seen[id] {
				t.Fatalf("row %s twice", id)
			}
			seen[id] = true
		}
		next = moreURL(rows)
	}
	if len(seen) != n+2 || seen[secret.ID] || seen[inLab.ID] {
		t.Fatalf("all pages: %d rows (want %d), secret %v, nested %v", len(seen), n+2, seen[secret.ID], seen[inLab.ID])
	}

	// sort by name, descending (saved per user)
	if st := f.editor.postJSON("/admin/account/prefs", `{"sort":"name","sort_dir":"desc"}`, f.csrfEd, nil); st != http.StatusNoContent {
		t.Fatalf("prefs: %d", st)
	}
	_, page = f.editor.get("/admin/videos?tenant=" + f.tA.ID)
	if i, j := strings.Index(page, ">Week 1<"), strings.Index(page, ">Archive<"); i < 0 || j < 0 || i > j {
		t.Fatal("folders not sorted descending")
	}
	if i, j := strings.Index(page, ">lesson 449<"), strings.Index(page, ">lesson 448<"); i < 0 || j < 0 || i > j {
		t.Fatal("videos not sorted descending")
	}
	if !strings.Contains(page, `aria-sort="descending"`) {
		t.Fatal("header without aria-sort")
	}
	// the viewer's order is their own
	if _, vp := f.viewer.get("/admin/videos?tenant=" + f.tA.ID); strings.Index(vp, ">Archive<") > strings.Index(vp, ">Week 1<") {
		t.Fatal("sort leaked to another user")
	}

	// expanded folders are rendered expanded after a reload
	for _, id := range []string{week.ID, lab.ID} {
		if st := f.editor.postJSON("/admin/account/prefs", `{"expand":"`+id+`"}`, f.csrfEd, nil); st != http.StatusNoContent {
			t.Fatalf("expand: %d", st)
		}
	}
	_, page = f.editor.get("/admin/videos?tenant=" + f.tA.ID)
	if !strings.Contains(page, `aria-expanded="true"`) || !regexp.MustCompile(`aria-level="3"[^>]*\s+data-kind="video" data-id="`+inLab.ID).MatchString(page) {
		t.Fatal("remembered expansion not rendered")
	}

	// expanding over htmx: the folder's rows one level deeper
	r, rows := f.editor.do(http.MethodGet, "/admin/videos/rows?folder="+week.ID+"&level=2", nil, map[string]string{"HX-Request": "true"})
	if r.StatusCode != http.StatusOK || !strings.Contains(rows, `data-id="`+lab.ID+`"`) || !strings.Contains(rows, `aria-level="2"`) {
		t.Fatalf("children: %d", r.StatusCode)
	}

	// bad paging parameters
	for _, q := range []string{"level=0", "level=99", "level=1&offset=13", "level=1&offset=-200"} {
		if r, _ := f.editor.get("/admin/videos/rows?" + q); r.StatusCode != http.StatusBadRequest {
			t.Errorf("rows?%s: %d, want 400", q, r.StatusCode)
		}
	}

	// tenant isolation: another tenant's folder is 404, its tenant parameter is ignored
	if r, _ := f.adminB.get("/admin/videos/rows?folder=" + week.ID + "&level=2"); r.StatusCode != http.StatusNotFound {
		t.Errorf("cross-tenant folder rows: %d", r.StatusCode)
	}
	_, rows = f.adminB.get("/admin/videos/rows?tenant=" + f.tA.ID + "&in=1&level=1&offset=0")
	if strings.Contains(rows, "lesson 000") || !strings.Contains(rows, secret.ID) {
		t.Error("tenant parameter of a tenant user was honoured")
	}
	if _, page := f.adminB.get("/admin/videos?tenant=" + f.tA.ID); strings.Contains(page, "lesson 000") || strings.Contains(page, week.ID) {
		t.Error("cross-tenant page")
	}

	// search is flat: the nested video is found with its folder
	_, page = f.editor.get("/admin/videos?tenant=" + f.tA.ID + "&q=lab-video")
	if _, ids := rowIDs(page); len(ids) != 1 || ids[0] != inLab.ID || !strings.Contains(page, `folder=`+lab.ID+`">Lab<`) {
		t.Fatalf("search: %v", ids)
	}

	// the viewer sees the list without move/delete/rename actions or draggable rows
	_, vp := f.viewer.get("/admin/videos?tenant=" + f.tA.ID)
	if strings.Contains(vp, `draggable="true"`) || strings.Contains(vp, `data-act="delete"`) || strings.Contains(vp, `data-act="move"`) ||
		strings.Contains(vp, `data-act="rename"`) || !strings.Contains(vp, `data-can-edit="false"`) {
		t.Error("viewer gets editing affordances")
	}
	if !strings.Contains(page, `data-can-edit="true"`) {
		t.Error("editor without editing")
	}
}

// TestFinderRootDropTarget: the path above the heading, whose first link is the drop target for
// the top level, is there in every view while browsing, at the top level too; a search has none.
func TestFinderRootDropTarget(t *testing.T) {
	f := newFinderFixture(t)
	course := f.folder(f.tA, nil, "Course")
	f.video(f.tA, &course.ID, "in course")
	root := `<a href="/admin/videos?tenant=` + f.tA.ID + `" data-drop-folder="" data-tenant="` + f.tA.ID + `">`
	crumbs := func(page string) string {
		i := strings.Index(page, `<nav class="crumbs"`)
		if i < 0 {
			return ""
		}
		return page[i : i+strings.Index(page[i:], "</nav>")]
	}
	for _, view := range []string{"list", "grid", "gallery", "columns"} {
		if st, _ := f.editor.jsonDo("/admin/account/prefs", `{"view":"`+view+`"}`, f.csrfEd); st != http.StatusNoContent && st != http.StatusOK {
			t.Fatalf("prefs %s: %d", view, st)
		}
		for _, path := range []string{"/admin/videos?tenant=" + f.tA.ID, "/admin/videos?tenant=" + f.tA.ID + "&folder=" + course.ID} {
			if _, page := f.editor.get(path); !strings.Contains(crumbs(page), root) {
				t.Errorf("%s (%s): no top-level drop target in %q", path, view, crumbs(page))
			}
		}
		if _, page := f.editor.get("/admin/videos?tenant=" + f.tA.ID + "&q=course"); crumbs(page) != "" {
			t.Errorf("search (%s) shows a folder path", view)
		}
	}
}

// TestFinderMove: drag-and-drop and the move dialog. Every item is checked before anything moves.
func TestFinderMove(t *testing.T) {
	f := newFinderFixture(t)
	ctx := context.Background()
	a := f.folder(f.tA, nil, "A")
	aa := f.folder(f.tA, &a.ID, "AA")
	b := f.folder(f.tA, nil, "B")
	v1 := f.video(f.tA, nil, "one")
	v2 := f.video(f.tA, &a.ID, "two")
	fb := f.folder(f.tB, nil, "B's")
	vb := f.video(f.tB, nil, "b-video")

	folderOf := func(id string) string {
		v, err := f.e.videos.GetAny(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if v.FolderID == nil {
			return ""
		}
		return *v.FolderID
	}
	parentOf := func(id string) string {
		fd, err := f.e.q.GetFolder(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if fd.ParentID == nil {
			return ""
		}
		return *fd.ParentID
	}
	body := func(videos, folders []string, target string, tenant string) string {
		bs, _ := json.Marshal(map[string]any{"video_ids": videos, "folder_ids": folders, "target": target, "tenant_id": tenant})
		return string(bs)
	}

	cases := []struct {
		name string
		b    *browser
		csrf string
		body string
		want int
	}{
		{"viewer", f.viewer, f.csrfVi, body([]string{v1.ID}, nil, b.ID, ""), http.StatusForbidden},
		{"no csrf", f.editor, "", body([]string{v1.ID}, nil, b.ID, ""), http.StatusForbidden},
		{"folder into itself", f.editor, f.csrfEd, body([]string{v1.ID}, []string{a.ID}, a.ID, ""), http.StatusConflict},
		{"folder below itself", f.editor, f.csrfEd, body([]string{v1.ID}, []string{a.ID}, aa.ID, ""), http.StatusConflict},
		{"other tenant's target", f.editor, f.csrfEd, body([]string{v1.ID}, nil, fb.ID, ""), http.StatusNotFound},
		{"other tenant's video", f.editor, f.csrfEd, body([]string{v1.ID, vb.ID}, nil, b.ID, ""), http.StatusNotFound},
		{"other tenant's top level", f.editor, f.csrfEd, body([]string{v2.ID}, nil, "", f.tB.ID), http.StatusNotFound},
		{"B moves A's items", f.adminB, f.csrfB, body([]string{v1.ID}, nil, fb.ID, ""), http.StatusNotFound},
		{"B moves A's folder to its top", f.adminB, f.csrfB, body(nil, []string{a.ID}, "", f.tB.ID), http.StatusNotFound},
		{"unknown field", f.editor, f.csrfEd, `{"video_ids":["` + v1.ID + `"],"target":"","tenant_id":"` + f.tA.ID + `","x":1}`, http.StatusBadRequest},
		{"bad id", f.editor, f.csrfEd, body([]string{"nope"}, nil, b.ID, ""), http.StatusBadRequest},
		{"nothing", f.editor, f.csrfEd, body(nil, nil, b.ID, ""), http.StatusBadRequest},
	}
	for _, c := range cases {
		if st, out := c.b.jsonDo("/admin/items/move", c.body, c.csrf); st != c.want {
			t.Errorf("%s: %d %v, want %d", c.name, st, out, c.want)
		}
	}
	if folderOf(v1.ID) != "" || folderOf(v2.ID) != a.ID || parentOf(a.ID) != "" || folderOf(vb.ID) != "" {
		t.Fatal("a rejected move moved something")
	}

	// a video and a folder into B, then the video back to the top level
	st, out := f.editor.jsonDo("/admin/items/move", body([]string{v1.ID}, []string{a.ID}, b.ID, ""), f.csrfEd)
	if st != http.StatusOK || out["moved"] != float64(2) {
		t.Fatalf("move: %d %v", st, out)
	}
	if folderOf(v1.ID) != b.ID || parentOf(a.ID) != b.ID || folderOf(v2.ID) != a.ID || parentOf(aa.ID) != a.ID {
		t.Fatal("move result")
	}
	if st, _ := f.editor.jsonDo("/admin/items/move", body([]string{v1.ID}, nil, "", f.tA.ID), f.csrfEd); st != http.StatusOK || folderOf(v1.ID) != "" {
		t.Fatalf("move to top level: %d", st)
	}
	if !contains(f.e.auditActions(), "folder.move") || !contains(f.e.auditActions(), "video.move") {
		t.Error("moves not audited")
	}
}

// TestFinderDeleteRename: bulk delete (folders recursively) and in-place rename.
func TestFinderDeleteRename(t *testing.T) {
	f := newFinderFixture(t)
	ctx := context.Background()
	a := f.folder(f.tA, nil, "A")
	sub := f.folder(f.tA, &a.ID, "sub")
	inSub := f.video(f.tA, &sub.ID, "deep")
	loose := f.video(f.tA, nil, "loose")
	keep := f.video(f.tA, nil, "keep")
	vb := f.video(f.tB, nil, "b-video")
	ids := func(videos, folders []string) string {
		bs, _ := json.Marshal(map[string]any{"video_ids": videos, "folder_ids": folders})
		return string(bs)
	}
	deleted := func(id string) bool {
		v, err := f.e.videos.GetAny(ctx, id)
		return err == nil && v.DeletedAt != nil
	}

	if st, _ := f.viewer.jsonDo("/admin/items/delete", ids([]string{loose.ID}, nil), f.csrfVi); st != http.StatusForbidden {
		t.Errorf("viewer delete: %d", st)
	}
	if st, _ := f.editor.jsonDo("/admin/items/delete", ids([]string{loose.ID}, nil), ""); st != http.StatusForbidden {
		t.Errorf("delete without csrf: %d", st)
	}
	if st, _ := f.adminB.jsonDo("/admin/items/delete", ids([]string{loose.ID, vb.ID}, nil), f.csrfB); st != http.StatusNotFound {
		t.Errorf("cross-tenant delete: %d", st)
	}
	if st, _ := f.adminB.jsonDo("/admin/items/delete", ids(nil, []string{a.ID}), f.csrfB); st != http.StatusNotFound {
		t.Errorf("cross-tenant folder delete: %d", st)
	}
	if st, _ := f.editor.jsonDo("/admin/items/delete", ids([]string{loose.ID, vb.ID}, nil), f.csrfEd); st != http.StatusNotFound {
		t.Errorf("mixed-tenant delete: %d", st)
	}
	if deleted(loose.ID) || deleted(vb.ID) || deleted(inSub.ID) {
		t.Fatal("a rejected delete deleted something")
	}
	st, out := f.editor.jsonDo("/admin/items/delete", ids([]string{loose.ID, inSub.ID}, []string{a.ID, sub.ID}), f.csrfEd)
	if st != http.StatusOK {
		t.Fatalf("delete: %d %v", st, out)
	}
	if !deleted(loose.ID) || !deleted(inSub.ID) || deleted(keep.ID) {
		t.Fatal("delete result")
	}
	if _, err := f.e.q.GetFolder(ctx, sub.ID); err == nil {
		t.Fatal("sub-folder survived")
	}

	// rename a video (form, JSON answer) and a folder (the folder route answers JSON when asked)
	hdr := map[string]string{"X-CSRF-Token": f.csrfEd, "Accept": "application/json"}
	r, b := f.editor.do(http.MethodPost, "/admin/videos/"+keep.ID+"/rename", map[string][]string{"name": {"  Kept  "}}, hdr)
	if r.StatusCode != http.StatusOK || !strings.Contains(b, `"title":"Kept"`) {
		t.Fatalf("rename video: %d %s", r.StatusCode, b)
	}
	if r, _ := f.editor.do(http.MethodPost, "/admin/videos/"+keep.ID+"/rename", map[string][]string{"name": {strings.Repeat("x", 600)}}, hdr); r.StatusCode != http.StatusBadRequest {
		t.Errorf("long title: %d", r.StatusCode)
	}
	if r, _ := f.editor.do(http.MethodPost, "/admin/videos/"+loose.ID+"/rename", map[string][]string{"name": {"x"}}, hdr); r.StatusCode != http.StatusNotFound {
		t.Errorf("rename deleted video: %d", r.StatusCode)
	}
	if r, _ := f.viewer.do(http.MethodPost, "/admin/videos/"+keep.ID+"/rename", map[string][]string{"name": {"x"}},
		map[string]string{"X-CSRF-Token": f.csrfVi}); r.StatusCode != http.StatusForbidden {
		t.Errorf("viewer rename: %d", r.StatusCode)
	}
	if r, _ := f.adminB.do(http.MethodPost, "/admin/videos/"+keep.ID+"/rename", map[string][]string{"name": {"x"}},
		map[string]string{"X-CSRF-Token": f.csrfB}); r.StatusCode != http.StatusNotFound {
		t.Errorf("cross-tenant rename: %d", r.StatusCode)
	}
	fd := f.folder(f.tA, nil, "Old")
	r, b = f.editor.do(http.MethodPost, "/admin/folders/"+fd.ID+"/rename", map[string][]string{"name": {"New"}}, hdr)
	if r.StatusCode != http.StatusOK || !strings.Contains(b, `"name":"New"`) {
		t.Fatalf("rename folder: %d %s", r.StatusCode, b)
	}
	f.folder(f.tA, nil, "Taken")
	if r, _ := f.editor.do(http.MethodPost, "/admin/folders/"+fd.ID+"/rename", map[string][]string{"name": {"Taken"}}, hdr); r.StatusCode != http.StatusBadRequest {
		t.Errorf("rename to a taken name: %d", r.StatusCode)
	}
}

// TestFinderQuickLook: a player for ready videos, a notice otherwise; tenant-scoped.
func TestFinderQuickLook(t *testing.T) {
	f := newFinderFixture(t)
	ready := f.video(f.tA, nil, "ready")
	if _, err := f.e.pool.Exec(context.Background(), `UPDATE videos SET status = 'ready', has_poster = true WHERE id = $1`, ready.ID); err != nil {
		t.Fatal(err)
	}
	pending := f.video(f.tA, nil, "pending")
	r, b := f.viewer.do(http.MethodGet, "/admin/videos/"+ready.ID+"/quicklook", nil, map[string]string{"HX-Request": "true"})
	if r.StatusCode != http.StatusOK || !strings.Contains(b, `id="player"`) || !strings.Contains(b, "master.m3u8") || strings.Contains(b, "<html") {
		t.Fatalf("quick look: %d", r.StatusCode)
	}
	if _, b := f.viewer.get("/admin/videos/" + pending.ID + "/quicklook"); strings.Contains(b, `id="player"`) {
		t.Error("player for a video that is not ready")
	}
	if r, _ := f.adminB.get("/admin/videos/" + ready.ID + "/quicklook"); r.StatusCode != http.StatusNotFound {
		t.Errorf("cross-tenant quick look: %d", r.StatusCode)
	}
}

// TestFinderCardViews (Phase 17): the grid shows folder cards with a mosaic of their own posters
// (only ready videos with a poster, never another tenant's), the gallery has its stage and strip,
// card size and view are remembered, and the gallery panel of quick look stays in scope.
func TestFinderCardViews(t *testing.T) {
	f := newFinderFixture(t)
	ctx := context.Background()
	course := f.folder(f.tA, nil, "Course")
	var posters []string
	for _, n := range []string{"b", "a", "c"} {
		v := f.video(f.tA, &course.ID, "lesson "+n)
		posters = append(posters, v.ID)
	}
	notReady := f.video(f.tA, &course.ID, "not ready")
	if _, err := f.e.pool.Exec(ctx, `UPDATE videos SET status = 'ready', has_poster = true WHERE id = ANY($1)`, posters); err != nil {
		t.Fatal(err)
	}
	other := f.folder(f.tB, nil, "Course")
	vb := f.video(f.tB, &other.ID, "bravo lesson")
	if _, err := f.e.pool.Exec(ctx, `UPDATE videos SET status = 'ready', has_poster = true WHERE id = $1`, vb.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.e.q.CreateSubtitleTrack(ctx, db.CreateSubtitleTrackParams{TenantID: f.tA.ID, VideoID: posters[0], Language: "uz", Label: "UZ",
		Source: "upload", Vtt: "WEBVTT\n\n00:00.000 --> 00:01.000\nSalom\n", CueCount: 1}); err != nil {
		t.Fatal(err)
	}

	if st, _ := f.editor.jsonDo("/admin/account/prefs", `{"view":"grid","grid_size":"l"}`, f.csrfEd); st != http.StatusNoContent && st != http.StatusOK {
		t.Fatalf("prefs: %d", st)
	}
	_, page := f.editor.get("/admin/videos")
	if !strings.Contains(page, `class="fgrid" data-size="l"`) || !strings.Contains(page, `data-grid-size`) {
		t.Fatal("grid view with the remembered card size not rendered")
	}
	m := regexp.MustCompile(`fcard-mosaic m(\d)`).FindStringSubmatch(page)
	if m == nil || m[1] != "3" || strings.Count(page, `class="fm-empty"`) != 1 {
		t.Errorf("folder mosaic: %v, empty tiles %d (want 3 posters + 1)", m, strings.Count(page, `class="fm-empty"`))
	}
	for _, id := range posters {
		if !strings.Contains(page, "/"+id+"/poster.jpg") {
			t.Errorf("mosaic misses the poster of %s", id)
		}
	}
	if strings.Contains(page, "/"+notReady.ID+"/poster.jpg") || strings.Contains(page, vb.ID) {
		t.Error("mosaic shows a video that is not ready or another tenant's")
	}

	if st, _ := f.editor.jsonDo("/admin/account/prefs", `{"view":"gallery"}`, f.csrfEd); st != http.StatusNoContent && st != http.StatusOK {
		t.Fatalf("prefs: %d", st)
	}
	_, page = f.editor.get("/admin/videos")
	if !strings.Contains(page, `id="gal-stage"`) || !strings.Contains(page, `class="gal-strip"`) || !strings.Contains(page, `data-mode="gallery"`) {
		t.Fatal("gallery view not rendered")
	}
	r, b := f.viewer.do(http.MethodGet, "/admin/videos/"+posters[0]+"/quicklook?panel=gallery", nil, map[string]string{"HX-Request": "true"})
	if r.StatusCode != http.StatusOK || !strings.Contains(b, `class="gal-meta"`) || !strings.Contains(b, `<span class="lang-chip">uz</span>`) ||
		!strings.Contains(b, `id="player"`) || strings.Contains(b, "<html") {
		t.Fatalf("gallery panel: %d", r.StatusCode)
	}
	if r, _ := f.adminB.get("/admin/videos/" + posters[0] + "/quicklook?panel=gallery"); r.StatusCode != http.StatusNotFound {
		t.Errorf("cross-tenant gallery panel: %d", r.StatusCode)
	}
}

// TestFinderColumnsAndSprites: the columns view (a column per level, a preview panel), compact
// rows, and the hover-preview frames on cards (only for the video's current version).
func TestFinderColumnsAndSprites(t *testing.T) {
	f := newFinderFixture(t)
	ctx := context.Background()
	course := f.folder(f.tA, nil, "Course")
	f.folder(f.tA, &course.ID, "Week 1")
	withFrames := f.video(f.tA, &course.ID, "with frames")
	stale := f.video(f.tA, &course.ID, "old frames")
	if _, err := f.e.pool.Exec(ctx, `UPDATE videos SET status = 'ready', has_poster = true, sprite_version = 0, sprite_count = 40 WHERE id = $1`, withFrames.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.e.pool.Exec(ctx, `UPDATE videos SET status = 'ready', version = 2, sprite_version = 1, sprite_count = 40 WHERE id = $1`, stale.ID); err != nil {
		t.Fatal(err)
	}

	if st, _ := f.editor.jsonDo("/admin/account/prefs", `{"view":"columns","density":"compact"}`, f.csrfEd); st != http.StatusNoContent && st != http.StatusOK {
		t.Fatalf("prefs: %d", st)
	}
	_, page := f.editor.get("/admin/videos?tenant=" + f.tA.ID)
	if !strings.Contains(page, `class="fcols" data-density="compact"`) || !strings.Contains(page, `class="fcol" role="listbox"`) ||
		!strings.Contains(page, `data-mode="columns"`) || !strings.Contains(page, `data-view="columns" data-key="3"`) {
		t.Fatal("columns view with compact rows not rendered")
	}
	if !strings.Contains(page, `class="fr fci fci-folder"`) || !strings.Contains(page, `data-name="Course"`) || strings.Contains(page, `data-name="Week 1"`) {
		t.Error("the first column holds the top level only")
	}
	// the next column: a folder's contents, rendered as column items
	r, b := f.editor.do(http.MethodGet, "/admin/videos/rows?folder="+course.ID+"&level=1", nil, map[string]string{"HX-Request": "true"})
	if r.StatusCode != http.StatusOK || !strings.Contains(b, `data-name="Week 1"`) || !strings.Contains(b, `class="fr fci"`) || !strings.Contains(b, `draggable="true"`) {
		t.Fatalf("column contents: %d", r.StatusCode)
	}
	if r, _ := f.adminB.get("/admin/videos/rows?folder=" + course.ID + "&level=1"); r.StatusCode != http.StatusNotFound {
		t.Errorf("cross-tenant column: %d", r.StatusCode)
	}
	// the preview at the end of the columns
	r, b = f.viewer.do(http.MethodGet, "/admin/videos/"+withFrames.ID+"/quicklook?panel=column", nil, map[string]string{"HX-Request": "true"})
	if r.StatusCode != http.StatusOK || !strings.Contains(b, `class="fcol-pv-media"`) || !strings.Contains(b, `/poster.jpg`) ||
		!strings.Contains(b, `data-col-ql`) || !strings.Contains(b, `data-item-menu`) || strings.Contains(b, "<html") {
		t.Fatalf("column preview: %d", r.StatusCode)
	}
	if r, _ := f.adminB.get("/admin/videos/" + withFrames.ID + "/quicklook?panel=column"); r.StatusCode != http.StatusNotFound {
		t.Errorf("cross-tenant column preview: %d", r.StatusCode)
	}

	// cards: frames of the current version only, signed like the poster
	if st, _ := f.editor.jsonDo("/admin/account/prefs", `{"view":"grid"}`, f.csrfEd); st != http.StatusNoContent && st != http.StatusOK {
		t.Fatalf("prefs: %d", st)
	}
	_, page = f.editor.get("/admin/videos?tenant=" + f.tA.ID + "&folder=" + course.ID)
	m := regexp.MustCompile(`data-sprite="(/hls/[A-Za-z0-9_-]{22}/\d+/` + withFrames.ID + `/sprites/0/sprite\.jpg)" data-sprite-n="40"`).FindStringSubmatch(page)
	if m == nil {
		t.Error("card without its frame sheet")
	}
	if strings.Contains(page, stale.ID+"/sprites/") {
		t.Error("frames of an old version offered")
	}
	if strings.Contains(page, `data-density`) && strings.Contains(page, `class="icon-btn" data-density`) {
		t.Error("the grid has no density toggle (card size instead)")
	}

	// Phase 18: with the tenant's HLS origin lock on, poster and frame links are locked (the
	// same-origin page still loads them), never app links; the quick look's player too.
	if _, err := f.e.q.SetTenantHLSOriginLock(ctx, db.SetTenantHLSOriginLockParams{ID: f.tA.ID, HlsOriginLock: true}); err != nil {
		t.Fatal(err)
	}
	_, page = f.editor.get("/admin/videos?tenant=" + f.tA.ID + "&folder=" + course.ID)
	locked := `/hls/[A-Za-z0-9_-]{22}/\d+/l/` + withFrames.ID
	if !regexp.MustCompile(`data-sprite="`+locked+`/sprites/0/sprite\.jpg"`).MatchString(page) ||
		!regexp.MustCompile(`src="`+locked+`/poster\.jpg"`).MatchString(page) || strings.Contains(page, "/a/"+withFrames.ID) {
		t.Error("locked tenant: poster or frame link is not locked")
	}
	if _, b := f.viewer.do(http.MethodGet, "/admin/videos/"+withFrames.ID+"/quicklook", nil, map[string]string{"HX-Request": "true"}); !regexp.MustCompile(`data-src="` + locked + `/master\.m3u8"`).MatchString(b) {
		t.Error("locked tenant: quick look player link is not locked")
	}
}
