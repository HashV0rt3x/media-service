package admin

// UI strings of Phase 16 (upload manager widget, Finder list), merged into messages at start-up.
var messagesPhase16 = map[string]map[string]string{ // #nosec G101 -- UI labels, not credentials
	"uz": { // #nosec G101 -- UI labels, not credentials
		"upw.region": "Yuklash menejeri", "upw.title": "Yuklashlar",
		"upw.count": "{done} / {total} yuklandi · {pct}%", "upw.expand": "Yuklashlar roʻyxatini ochish", "upw.collapse": "Roʻyxatni yigʻish",
		"upw.minimize": "Kichraytirish", "upw.restore": "Yuklashlar oynasini ochish",
		"upw.interrupted":  "{n} ta yuklash uzildi — davom ettirish uchun xuddi shu fayllarni tanlang",
		"upw.choose_files": "Fayllarni tanlash", "upw.choose_folder": "Papkani tanlash",
		"upw.not_in_queue":   "{n} ta fayl navbatda yoʻq edi — oʻtkazib yuborildi",
		"upw.revoked":        "Yuklash ruxsati bekor qilindi (tizimdan chiqildi, sessiya tugadi yoki rol oʻzgardi). Qayta kiring va xuddi shu fayllarni tanlang — yuklash serverdagi joyidan davom etadi.",
		"upw.session_ended":  "Sessiya tugadi — yuklashlar toʻxtatildi. Qayta kiring va xuddi shu fayllarni tanlang — yuklash serverdagi joyidan davom etadi.",
		"upw.sign_in":        "Qayta kirish",
		"upw.logout_confirm": "{n} ta yuklash davom etmoqda. Chiqsangiz, ular toʻxtaydi (keyin xuddi shu fayllarni tanlab davom ettirish mumkin). Chiqilsinmi?",
		"upw.open_folder":    "Papkani ochish", "upw.all_done": "Hamma yuklashlar tugadi",
		"upw.speed": "{speed}/s · ~{eta} qoldi", "upw.stalled": "kutilmoqda…",
		"upw.dropped":  "{n} ta fayl \"{folder}\" papkasiga navbatga qoʻyildi",
		"upw.root":     "Bosh papka",
		"finder.label": "Papkalar va videolar", "col.languages": "Tillar", "col.modified": "Oʻzgartirilgan",
		"finder.view": "Koʻrinish", "finder.view_list": "Roʻyxat", "finder.view_grid": "Panjara",
		"finder.open": "Ochish", "finder.rename": "Nomini oʻzgartirish", "finder.move": "Koʻchirish…",
		"finder.copy_embed": "Embed havolani nusxalash", "finder.upload_here": "Shu yerga yuklash", "finder.delete": "Oʻchirish",
		"finder.more": "Amallar", "finder.expand": "Yoyish", "finder.quicklook": "Tezkor koʻrish", "finder.close": "Yopish",
		"finder.delete_title": "Oʻchirishni tasdiqlang", "finder.delete_confirm": "{n} ta element oʻchirilsinmi? Papkalar ichidagi hamma narsa bilan birga oʻchiriladi.",
		"finder.rename_title": "Yangi nom", "finder.move_title": "Qaysi papkaga koʻchirilsin?", "finder.moved": "{n} ta element koʻchirildi",
		"finder.deleted": "{n} ta element oʻchirildi", "finder.renamed": "Nomi oʻzgartirildi", "finder.copied": "Embed havola nusxalandi",
		"finder.loading": "Yuklanmoqda…", "finder.selected": "{n} ta tanlangan", "finder.not_ready": "Video hali tayyor emas — koʻrib boʻlmaydi.",
		"finder.drop_here": "Fayllarni yuklash uchun tashlang", "finder.queued": "{n} ta fayl \"{folder}\" papkasiga yuklash navbatiga qoʻyildi",
		"finder.keys":  "↑↓ tanlash · Shift/Ctrl bilan bir nechta · → yoyish · ← yigʻish · Enter ochish · Probel koʻrish · Delete oʻchirish · 1–4 koʻrinish",
		"finder.error": "Amal bajarilmadi", "finder.sort_by": "{col} boʻyicha saralash",
	},
	"en": { // #nosec G101 -- UI labels, not credentials
		"upw.region": "Upload manager", "upw.title": "Uploads",
		"upw.count": "{done} / {total} uploaded · {pct}%", "upw.expand": "Show the upload list", "upw.collapse": "Hide the upload list",
		"upw.minimize": "Minimize", "upw.restore": "Show uploads",
		"upw.interrupted":  "{n} uploads were interrupted — choose the same files to continue",
		"upw.choose_files": "Choose files", "upw.choose_folder": "Choose folder",
		"upw.not_in_queue":   "{n} files were not in the queue — ignored",
		"upw.revoked":        "Upload permission was withdrawn (signed out, session ended or role changed). Sign in again and choose the same files — uploads continue from where the server stopped.",
		"upw.session_ended":  "Your session ended — uploads were stopped. Sign in again and choose the same files — uploads continue from where the server stopped.",
		"upw.sign_in":        "Sign in again",
		"upw.logout_confirm": "{n} uploads are running. Signing out stops them (you can continue later by choosing the same files). Sign out?",
		"upw.open_folder":    "Open folder", "upw.all_done": "All uploads finished",
		"upw.speed": "{speed}/s · ~{eta} left", "upw.stalled": "waiting…",
		"upw.dropped":  "{n} files queued for \"{folder}\"",
		"upw.root":     "Top level",
		"finder.label": "Folders and videos", "col.languages": "Languages", "col.modified": "Modified",
		"finder.view": "View", "finder.view_list": "List", "finder.view_grid": "Grid",
		"finder.open": "Open", "finder.rename": "Rename", "finder.move": "Move…",
		"finder.copy_embed": "Copy embed link", "finder.upload_here": "Upload here", "finder.delete": "Delete",
		"finder.more": "Actions", "finder.expand": "Expand", "finder.quicklook": "Quick look", "finder.close": "Close",
		"finder.delete_title": "Confirm deletion", "finder.delete_confirm": "Delete {n} items? Folders are deleted with everything in them.",
		"finder.rename_title": "New name", "finder.move_title": "Move to which folder?", "finder.moved": "{n} items moved",
		"finder.deleted": "{n} items deleted", "finder.renamed": "Renamed", "finder.copied": "Embed link copied",
		"finder.loading": "Loading…", "finder.selected": "{n} selected", "finder.not_ready": "The video is not ready yet — nothing to preview.",
		"finder.drop_here": "Drop files to upload", "finder.queued": "{n} files queued for upload to \"{folder}\"",
		"finder.keys":  "↑↓ select · Shift/Ctrl for several · → expand · ← collapse · Enter open · Space preview · Delete delete · 1–4 view",
		"finder.error": "The action failed", "finder.sort_by": "Sort by {col}",
	},
}

func init() {
	for lang, m := range messagesPhase16 {
		for k, v := range m {
			messages[lang][k] = v
		}
	}
}
