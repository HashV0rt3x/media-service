// Package lang knows the languages a track can be tagged with: ISO 639-1 codes, their
// ISO 639-2 equivalents (as written by ffprobe/Matroska/MP4 tags) and each language's own name
// (endonym), which is what players show ("Oʻzbekcha", "Русский", "English").
package lang

import (
	"sort"
	"strings"
)

// Undetermined is the code of a track whose language is not known (ISO 639-2 "und").
const Undetermined = "und"

// Language is one supported language.
type Language struct {
	Code    string // ISO 639-1, lower case
	Alpha3  string // ISO 639-2/T
	Alpha3B string // ISO 639-2/B when it differs
	Name    string // endonym
	English string
}

// table: code, 639-2/T, 639-2/B (or ""), endonym, English name. Uzbek uses U+02BB (ʻ).
var table = []Language{
	{"uz", "uzb", "", "Oʻzbekcha", "Uzbek"},
	{"ru", "rus", "", "Русский", "Russian"},
	{"en", "eng", "", "English", "English"},
	{"kk", "kaz", "", "Қазақша", "Kazakh"},
	{"tg", "tgk", "", "Тоҷикӣ", "Tajik"},
	{"ky", "kir", "", "Кыргызча", "Kyrgyz"},
	{"tk", "tuk", "", "Türkmençe", "Turkmen"},
	{"tr", "tur", "", "Türkçe", "Turkish"},
	{"az", "aze", "", "Azərbaycanca", "Azerbaijani"},
	{"tt", "tat", "", "Татарча", "Tatar"},
	{"ba", "bak", "", "Башҡортса", "Bashkir"},
	{"ug", "uig", "", "ئۇيغۇرچە", "Uyghur"},
	{"mn", "mon", "", "Монгол", "Mongolian"},
	{"fa", "fas", "per", "فارسی", "Persian"},
	{"ps", "pus", "", "پښتو", "Pashto"},
	{"ar", "ara", "", "العربية", "Arabic"},
	{"he", "heb", "", "עברית", "Hebrew"},
	{"ur", "urd", "", "اردو", "Urdu"},
	{"hi", "hin", "", "हिन्दी", "Hindi"},
	{"bn", "ben", "", "বাংলা", "Bengali"},
	{"zh", "zho", "chi", "中文", "Chinese"},
	{"ja", "jpn", "", "日本語", "Japanese"},
	{"ko", "kor", "", "한국어", "Korean"},
	{"vi", "vie", "", "Tiếng Việt", "Vietnamese"},
	{"th", "tha", "", "ไทย", "Thai"},
	{"id", "ind", "", "Bahasa Indonesia", "Indonesian"},
	{"ms", "msa", "may", "Bahasa Melayu", "Malay"},
	{"uk", "ukr", "", "Українська", "Ukrainian"},
	{"be", "bel", "", "Беларуская", "Belarusian"},
	{"ka", "kat", "geo", "ქართული", "Georgian"},
	{"hy", "hye", "arm", "Հայերեն", "Armenian"},
	{"de", "deu", "ger", "Deutsch", "German"},
	{"fr", "fra", "fre", "Français", "French"},
	{"es", "spa", "", "Español", "Spanish"},
	{"it", "ita", "", "Italiano", "Italian"},
	{"pt", "por", "", "Português", "Portuguese"},
	{"nl", "nld", "dut", "Nederlands", "Dutch"},
	{"pl", "pol", "", "Polski", "Polish"},
	{"cs", "ces", "cze", "Čeština", "Czech"},
	{"sk", "slk", "slo", "Slovenčina", "Slovak"},
	{"hu", "hun", "", "Magyar", "Hungarian"},
	{"ro", "ron", "rum", "Română", "Romanian"},
	{"bg", "bul", "", "Български", "Bulgarian"},
	{"sr", "srp", "", "Српски", "Serbian"},
	{"hr", "hrv", "", "Hrvatski", "Croatian"},
	{"sl", "slv", "", "Slovenščina", "Slovenian"},
	{"el", "ell", "gre", "Ελληνικά", "Greek"},
	{"lt", "lit", "", "Lietuvių", "Lithuanian"},
	{"lv", "lav", "", "Latviešu", "Latvian"},
	{"et", "est", "", "Eesti", "Estonian"},
	{"fi", "fin", "", "Suomi", "Finnish"},
	{"sv", "swe", "", "Svenska", "Swedish"},
	{"no", "nor", "", "Norsk", "Norwegian"},
	{"da", "dan", "", "Dansk", "Danish"},
	{"is", "isl", "ice", "Íslenska", "Icelandic"},
	{"ga", "gle", "", "Gaeilge", "Irish"},
	{"sq", "sqi", "alb", "Shqip", "Albanian"},
	{"mk", "mkd", "mac", "Македонски", "Macedonian"},
	{"sw", "swa", "", "Kiswahili", "Swahili"},
	{"am", "amh", "", "አማርኛ", "Amharic"},
	{"ta", "tam", "", "தமிழ்", "Tamil"},
	{"te", "tel", "", "తెలుగు", "Telugu"},
	{"ml", "mal", "", "മലയാളം", "Malayalam"},
	{"mr", "mar", "", "मराठी", "Marathi"},
	{"pa", "pan", "", "ਪੰਜਾਬੀ", "Punjabi"},
	{"gu", "guj", "", "ગુજરાતી", "Gujarati"},
	{"ne", "nep", "", "नेपाली", "Nepali"},
	{"si", "sin", "", "සිංහල", "Sinhala"},
	{"my", "mya", "bur", "မြန်မာ", "Burmese"},
	{"km", "khm", "", "ខ្មែរ", "Khmer"},
	{"lo", "lao", "", "ລາວ", "Lao"},
	{"tl", "tgl", "", "Tagalog", "Tagalog"},
	{"eo", "epo", "", "Esperanto", "Esperanto"},
	{"la", "lat", "", "Latina", "Latin"},
}

var byCode, byAlpha3 map[string]Language

func init() {
	byCode = map[string]Language{}
	byAlpha3 = map[string]Language{}
	for _, l := range table {
		byCode[l.Code] = l
		byAlpha3[l.Alpha3] = l
		if l.Alpha3B != "" {
			byAlpha3[l.Alpha3B] = l
		}
	}
}

// Lookup returns the language for an ISO 639-1 code.
func Lookup(code string) (Language, bool) {
	l, ok := byCode[strings.ToLower(code)]
	return l, ok
}

// Normalize maps a language tag as found in media files or file names ("uz", "UZB", "rus",
// "en-US", "pt_BR") to a supported ISO 639-1 code. ok is false for unknown or empty tags.
func Normalize(tag string) (string, bool) {
	t := strings.ToLower(strings.TrimSpace(tag))
	if i := strings.IndexAny(t, "-_"); i > 0 {
		t = t[:i]
	}
	switch len(t) {
	case 2:
		if l, ok := byCode[t]; ok {
			return l.Code, true
		}
	case 3:
		if l, ok := byAlpha3[t]; ok {
			return l.Code, true
		}
	}
	return "", false
}

// Valid reports whether code is a supported ISO 639-1 code or Undetermined.
func Valid(code string) bool {
	if code == Undetermined {
		return true
	}
	_, ok := byCode[code]
	return ok
}

// Name is the endonym of code ("Oʻzbekcha"); for unknown codes the code itself.
func Name(code string) string {
	if l, ok := byCode[code]; ok {
		return l.Name
	}
	if code == Undetermined {
		return "—"
	}
	return code
}

// All returns every supported language, Uzbek, Russian and English first, then by English name.
func All() []Language {
	out := append([]Language(nil), table...)
	first := map[string]int{"uz": 0, "ru": 1, "en": 2}
	sort.SliceStable(out, func(i, j int) bool {
		fi, iok := first[out[i].Code]
		fj, jok := first[out[j].Code]
		switch {
		case iok && jok:
			return fi < fj
		case iok != jok:
			return iok
		}
		return out[i].English < out[j].English
	})
	return out
}

// Sidecar is a file that belongs to a video by name: "lesson1.uz.srt" → base "lesson1",
// language "uz", extension "srt".
type Sidecar struct {
	Base     string
	Language string
	Ext      string // lower case, without the dot
	Kind     string // "subtitle" or "audio"
}

var subtitleExts = map[string]bool{"srt": true, "vtt": true}
var audioExts = map[string]bool{"m4a": true, "mp3": true, "aac": true, "wav": true, "ogg": true, "opus": true, "flac": true, "mka": true}

// ParseSidecar recognises "<base>.<lang>.<ext>" for subtitle and audio files. ok is false when
// the extension is not a sidecar type; err-like reasons are reported through reason when the
// extension fits but the language suffix is missing or unknown.
func ParseSidecar(name string) (sc Sidecar, ok bool, reason string) {
	dot := strings.LastIndexByte(name, '.')
	if dot <= 0 {
		return Sidecar{}, false, ""
	}
	ext := strings.ToLower(name[dot+1:])
	switch {
	case subtitleExts[ext]:
		sc.Kind = "subtitle"
	case audioExts[ext]:
		sc.Kind = "audio"
	default:
		return Sidecar{}, false, ""
	}
	sc.Ext = ext
	rest := name[:dot]
	d2 := strings.LastIndexByte(rest, '.')
	if d2 <= 0 {
		return sc, true, "no_language"
	}
	code, known := Normalize(rest[d2+1:])
	if !known {
		return sc, true, "unknown_language"
	}
	sc.Base, sc.Language = rest[:d2], code
	return sc, true, ""
}
