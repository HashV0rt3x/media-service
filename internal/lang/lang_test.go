package lang

import "testing"

func TestNormalize(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
		ok   bool
	}{
		{"uz", "uz", true}, {"UZB", "uz", true}, {"rus", "ru", true}, {"eng", "en", true},
		{"en-US", "en", true}, {"pt_BR", "pt", true}, {"ger", "de", true}, {"deu", "de", true},
		{"chi", "zh", true}, {"kk", "kk", true}, {"tg", "tg", true}, {"ky", "ky", true}, {"tr", "tr", true},
		{"und", "", false}, {"", "", false}, {"xx", "", false}, {"english", "", false}, {"u", "", false},
	} {
		got, ok := Normalize(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("Normalize(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestNames(t *testing.T) {
	for code, want := range map[string]string{"uz": "Oʻzbekcha", "ru": "Русский", "en": "English", "kk": "Қазақша", "und": "—", "zz": "zz"} {
		if got := Name(code); got != want {
			t.Errorf("Name(%q) = %q, want %q", code, got, want)
		}
	}
	if Name("uz") != "Oʻzbekcha" {
		t.Error("Uzbek endonym must use U+02BB")
	}
	all := All()
	if all[0].Code != "uz" || all[1].Code != "ru" || all[2].Code != "en" {
		t.Errorf("order: %s %s %s", all[0].Code, all[1].Code, all[2].Code)
	}
	seen := map[string]bool{}
	for _, l := range all {
		if seen[l.Code] || len(l.Code) != 2 || len(l.Alpha3) != 3 || l.Name == "" {
			t.Errorf("bad entry %+v", l)
		}
		seen[l.Code] = true
	}
	if !Valid("und") || !Valid("uz") || Valid("xx") || Valid("") {
		t.Error("Valid")
	}
}

func TestParseSidecar(t *testing.T) {
	for _, tc := range []struct {
		name   string
		want   Sidecar
		ok     bool
		reason string
	}{
		{"lesson1.uz.srt", Sidecar{"lesson1", "uz", "srt", "subtitle"}, true, ""},
		{"1-dars Tanishuv.ru.SRT", Sidecar{"1-dars Tanishuv", "ru", "srt", "subtitle"}, true, ""},
		{"lesson1.en.vtt", Sidecar{"lesson1", "en", "vtt", "subtitle"}, true, ""},
		{"lesson1.rus.srt", Sidecar{"lesson1", "ru", "srt", "subtitle"}, true, ""},
		{"lesson1.ru.m4a", Sidecar{"lesson1", "ru", "m4a", "audio"}, true, ""},
		{"a.b.c.kk.srt", Sidecar{"a.b.c", "kk", "srt", "subtitle"}, true, ""},
		{"lesson1.srt", Sidecar{Ext: "srt", Kind: "subtitle"}, true, "no_language"},
		{"lesson1.xx.srt", Sidecar{Ext: "srt", Kind: "subtitle"}, true, "unknown_language"},
		{"lesson1.mp4", Sidecar{}, false, ""},
		{"notes.txt", Sidecar{}, false, ""},
		{".uz.srt", Sidecar{Ext: "srt", Kind: "subtitle"}, true, "no_language"},
	} {
		got, ok, reason := ParseSidecar(tc.name)
		if got != tc.want || ok != tc.ok || reason != tc.reason {
			t.Errorf("ParseSidecar(%q) = %+v %v %q; want %+v %v %q", tc.name, got, ok, reason, tc.want, tc.ok, tc.reason)
		}
	}
}
