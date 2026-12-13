package admin

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func uuidN(i int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012x", i) }

func TestApplyPrefs(t *testing.T) {
	base := defaultPrefs()
	cases := []struct {
		name string
		body string
		ok   bool
		want func(UIPrefs) bool
	}{
		{"view", `{"view":"grid"}`, true, func(p UIPrefs) bool { return p.View == "grid" }},
		{"all scalar keys", `{"view":"gallery","sort":"size","sort_dir":"desc","density":"compact","grid_size":"xl"}`, true,
			func(p UIPrefs) bool {
				return p.View == "gallery" && p.Sort == "size" && p.SortDir == "desc" && p.Density == "compact" && p.GridSize == "xl"
			}},
		{"expand", `{"expand":"` + uuidN(1) + `"}`, true, func(p UIPrefs) bool { return p.IsExpanded(uuidN(1)) }},
		{"non-canonical uuid", `{"expand":"` + strings.ToUpper(uuidN(10)) + `"}`, false, nil},
		{"empty object", `{}`, true, func(p UIPrefs) bool { return p.View == "list" }},
		{"unknown key", `{"view":"grid","theme":"dark"}`, false, nil},
		{"stored-only key is not writable", `{"expanded_folders":[]}`, false, nil},
		{"bad view", `{"view":"table"}`, false, nil},
		{"markup in a value", `{"view":"<script>alert(1)</script>"}`, false, nil},
		{"bad sort", `{"sort":"created_at; drop table"}`, false, nil},
		{"bad dir", `{"sort_dir":"up"}`, false, nil},
		{"bad density", `{"density":"tight"}`, false, nil},
		{"bad grid size", `{"grid_size":"xxl"}`, false, nil},
		{"wrong type", `{"view":1}`, false, nil},
		{"null value", `{"view":null}`, true, func(p UIPrefs) bool { return p.View == "list" }},
		{"not a uuid", `{"expand":"../../etc"}`, false, nil},
		{"sidebar collapsed", `{"sidebar_collapsed":true}`, true, func(p UIPrefs) bool { return p.SidebarCollapsed && p.View == "list" }},
		{"sidebar expanded", `{"sidebar_collapsed":false}`, true, func(p UIPrefs) bool { return !p.SidebarCollapsed }},
		{"sidebar as a string", `{"sidebar_collapsed":"true"}`, false, nil},
		{"sidebar as a number", `{"sidebar_collapsed":1}`, false, nil},
		{"array body", `[]`, false, nil},
		{"two values", `{} {}`, false, nil},
		{"too large", `{"view":"grid"` + strings.Repeat(" ", maxPrefsBytes) + `}`, false, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := applyPrefs(base, []byte(tc.body))
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v, want ok=%v", err, tc.ok)
			}
			if tc.ok && !tc.want(p) {
				t.Fatalf("unexpected prefs %+v", p)
			}
		})
	}
}

func TestExpandedFoldersCapAndStorage(t *testing.T) {
	p := defaultPrefs()
	var err error
	for i := 0; i < 520; i++ {
		if p, err = applyPrefs(p, []byte(`{"expand":"`+uuidN(i)+`"}`)); err != nil {
			t.Fatal(err)
		}
	}
	if len(p.Expanded) != maxExpandedFolds || p.IsExpanded(uuidN(19)) || !p.IsExpanded(uuidN(20)) || !p.IsExpanded(uuidN(519)) {
		t.Fatalf("cap: %d folders, oldest kept=%v", len(p.Expanded), p.IsExpanded(uuidN(19)))
	}
	// Re-expanding moves a folder to the newest end; collapse removes it.
	p, _ = applyPrefs(p, []byte(`{"expand":"`+uuidN(20)+`"}`))
	if p.Expanded[len(p.Expanded)-1] != uuidN(20) {
		t.Fatal("re-expand did not refresh the folder")
	}
	p, _ = applyPrefs(p, []byte(`{"collapse":"`+uuidN(20)+`"}`))
	if p.IsExpanded(uuidN(20)) || len(p.Expanded) != maxExpandedFolds-1 {
		t.Fatal("collapse")
	}
	// The full document with 500 folders and every key set fits in 16 KB and reads back equal.
	p, _ = applyPrefs(p, []byte(`{"expand":"`+uuidN(1000)+`","view":"columns","sort":"modified","sort_dir":"desc","density":"compact","grid_size":"xl"}`))
	enc, err := encodePrefs(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(enc) > maxPrefsBytes {
		t.Fatalf("stored document is %d bytes", len(enc))
	}
	back, err := parsePrefs(enc)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(back) != fmt.Sprint(p) {
		t.Fatal("round trip changed the preferences")
	}
}

// The sidebar key is stored only when the sidebar is collapsed: a rollback to a release that
// rejects the key then only resets the preferences of users who collapsed it.
func TestSidebarPrefStoredOnlyWhenCollapsed(t *testing.T) {
	p, err := applyPrefs(defaultPrefs(), []byte(`{"sidebar_collapsed":true}`))
	if err != nil {
		t.Fatal(err)
	}
	enc, _ := encodePrefs(p)
	if string(enc) != `{"sidebar_collapsed":true}` {
		t.Fatalf("stored %s", enc)
	}
	if back, err := parsePrefs(enc); err != nil || !back.SidebarCollapsed {
		t.Fatalf("read back %+v, %v", back, err)
	}
	p, _ = applyPrefs(p, []byte(`{"sidebar_collapsed":false}`))
	if enc, _ := encodePrefs(p); string(enc) != `{}` {
		t.Fatalf("expanded sidebar stored as %s", enc)
	}
}

func TestParsePrefsRejectsTamperedDocuments(t *testing.T) {
	good, _ := encodePrefs(UIPrefs{View: "grid", Sort: "name", SortDir: "asc", Density: "comfortable", GridSize: "m"})
	tooMany := storedPrefs{}
	for i := 0; i < maxExpandedFolds+1; i++ {
		c, _ := compactUUID(uuidN(i))
		tooMany.Expanded = append(tooMany.Expanded, c)
	}
	many, _ := json.Marshal(tooMany)
	for _, tc := range []struct {
		name string
		doc  string
		ok   bool
	}{
		{"valid", string(good), true},
		{"empty object", `{}`, true},
		{"unknown key", `{"x":1}`, false},
		{"bad enum", `{"view":"<b>"}`, false},
		{"sidebar not a bool", `{"sidebar_collapsed":"yes"}`, false},
		{"bad folder", `{"expanded_folders":["not-base64!"]}`, false},
		{"canonical uuid not accepted in storage", `{"expanded_folders":["` + uuidN(1) + `"]}`, false},
		{"too many folders", string(many), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := parsePrefs([]byte(tc.doc))
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v, want ok=%v", err, tc.ok)
			}
			if !tc.ok && fmt.Sprint(p) != fmt.Sprint(defaultPrefs()) {
				t.Fatal("invalid document must fall back to defaults")
			}
		})
	}
}

func TestCompactUUID(t *testing.T) {
	for _, id := range []string{uuidN(0), uuidN(123456), "ffffffff-ffff-4fff-bfff-ffffffffffff", "0f1e2d3c-4b5a-4968-8776-a5b4c3d2e1f0"} {
		c, ok := compactUUID(id)
		if !ok || len(c) != 22 {
			t.Fatalf("compact %s: %q %v", id, c, ok)
		}
		back, ok := expandUUID(c)
		if !ok || back != id {
			t.Fatalf("expand %q = %s, want %s", c, back, id)
		}
	}
	if _, ok := compactUUID("nope"); ok {
		t.Fatal("invalid id compacted")
	}
}
