package admin

// UI strings of Phase 16 (upload manager widget, Finder list), merged into messages at start-up.
var messagesPhase16 = map[string]map[string]string{ // #nosec G101 -- UI labels, not credentials
	"uz": { // #nosec G101 -- UI labels, not credentials
		"upw.region": "Yuklash menejeri", "upw.title": "Yuklashlar",
		"upw.count": "{done} / {total} yuklandi · {pct}%", "upw.expand": "Yuklashlar ro'yxatini ochish", "upw.collapse": "Ro'yxatni yig'ish",
		"upw.minimize": "Kichraytirish", "upw.restore": "Yuklashlar oynasini ochish",
		"upw.interrupted":  "{n} ta yuklash uzildi — davom ettirish uchun xuddi shu fayllarni tanlang",
		"upw.choose_files": "Fayllarni tanlash", "upw.choose_folder": "Papkani tanlash",
		"upw.not_in_queue":   "{n} ta fayl navbatda yo'q edi — o'tkazib yuborildi",
		"upw.revoked":        "Yuklash ruxsati bekor qilindi (tizimdan chiqildi, sessiya tugadi yoki rol o'zgardi). Qayta kiring va xuddi shu fayllarni tanlang — yuklash serverdagi joyidan davom etadi.",
		"upw.session_ended":  "Sessiya tugadi — yuklashlar to'xtatildi. Qayta kiring va xuddi shu fayllarni tanlang — yuklash serverdagi joyidan davom etadi.",
		"upw.sign_in":        "Qayta kirish",
		"upw.logout_confirm": "{n} ta yuklash davom etmoqda. Chiqsangiz, ular to'xtaydi (keyin xuddi shu fayllarni tanlab davom ettirish mumkin). Chiqilsinmi?",
		"upw.open_folder":    "Papkani ochish", "upw.all_done": "Hamma yuklashlar tugadi",
		"upw.speed": "{speed}/s · ~{eta} qoldi", "upw.stalled": "kutilmoqda…",
		"upw.dropped":  "{n} ta fayl \"{folder}\" papkasiga navbatga qo'yildi",
		"upw.root":     "Bosh papka",
		"finder.label": "Papkalar va videolar", "col.languages": "Tillar", "col.modified": "O'zgartirilgan",
		"finder.view": "Ko'rinish", "finder.view_list": "Ro'yxat", "finder.view_grid": "Panjara",
		"finder.open": "Ochish", "finder.rename": "Nomini o'zgartirish", "finder.move": "Ko'chirish…",
		"finder.copy_embed": "Embed havolani nusxalash", "finder.upload_here": "Shu yerga yuklash", "finder.delete": "O'chirish",
		"finder.more": "Amallar", "finder.expand": "Yoyish", "finder.quicklook": "Tezkor ko'rish", "finder.close": "Yopish",
		"finder.delete_title": "O'chirishni tasdiqlang", "finder.delete_confirm": "{n} ta element o'chirilsinmi? Papkalar ichidagi hamma narsa bilan birga o'chiriladi.",
		"finder.rename_title": "Yangi nom", "finder.move_title": "Qaysi papkaga ko'chirilsin?", "finder.moved": "{n} ta element ko'chirildi",
		"finder.deleted": "{n} ta element o'chirildi", "finder.renamed": "Nomi o'zgartirildi", "finder.copied": "Embed havola nusxalandi",
		"finder.loading": "Yuklanmoqda…", "finder.selected": "{n} ta tanlangan", "finder.not_ready": "Video hali tayyor emas — ko'rib bo'lmaydi.",
		"finder.drop_here": "Fayllarni yuklash uchun tashlang", "finder.queued": "{n} ta fayl \"{folder}\" papkasiga yuklash navbatiga qo'yildi",
		"finder.keys":  "↑↓ tanlash · Shift/Ctrl bilan bir nechta · → yoyish · ← yig'ish · Enter ochish · Probel ko'rish · Delete o'chirish · 1–4 ko'rinish",
		"finder.error": "Amal bajarilmadi", "finder.sort_by": "{col} bo'yicha saralash",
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
