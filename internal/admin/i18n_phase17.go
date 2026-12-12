package admin

// UI strings of Phase 17 (grid and gallery views, visual refresh), merged into messages at start-up.
var messagesPhase17 = map[string]map[string]string{ // #nosec G101 -- UI labels, not credentials
	"uz": { // #nosec G101 -- UI labels, not credentials
		"finder.view_gallery": "Galereya",
		"finder.size":         "Kartochka o'lchami",
		"finder.size_s":       "Kichik", "finder.size_m": "O'rta", "finder.size_l": "Katta", "finder.size_xl": "Juda katta",
		"finder.keys_cards": "Strelkalar tanlash · Shift/Ctrl bilan bir nechta · Enter ochish · Probel ko'rish · Delete o'chirish",
		"gal.strip":         "Videolar tasmasi",
		"gal.pick":          "Ko'rish uchun video yoki papkani tanlang",
		"gal.resolution":    "Tasvir o'lchami",
		"gal.created":       "Yuklangan",
		"gal.processing":    "Video tayyorlanmoqda — tayyor bo'lgach shu yerda ko'rinadi.",
		"gal.no_poster":     "Poster yo'q",
		"gal.open_folder":   "Papkani ochish",
	},
	"en": { // #nosec G101 -- UI labels, not credentials
		"finder.view_gallery": "Gallery",
		"finder.size":         "Card size",
		"finder.size_s":       "Small", "finder.size_m": "Medium", "finder.size_l": "Large", "finder.size_xl": "Extra large",
		"finder.keys_cards": "Arrows select · Shift/Ctrl for several · Enter open · Space preview · Delete delete",
		"gal.strip":         "Video strip",
		"gal.pick":          "Choose a video or folder to preview",
		"gal.resolution":    "Resolution",
		"gal.created":       "Uploaded",
		"gal.processing":    "The video is being prepared — it appears here when ready.",
		"gal.no_poster":     "No poster",
		"gal.open_folder":   "Open folder",
	},
}

func init() {
	for lang, m := range messagesPhase17 {
		for k, v := range m {
			messages[lang][k] = v
		}
	}
}
