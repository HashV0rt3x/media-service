package admin

// UI strings of Phase 16 (upload manager widget, Finder list), merged into messages at start-up.
var messagesPhase16 = map[string]map[string]string{ // #nosec G101 -- UI labels, not credentials
	"uz": { // #nosec G101 -- UI labels, not credentials
		"upw.region": "Yuklash menejeri", "upw.title": "Yuklashlar",
		"upw.count": "{done}/{total} · {pct}%", "upw.expand": "Yuklashlar ro'yxatini ochish", "upw.collapse": "Ro'yxatni yig'ish",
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
		"upw.dropped": "{n} ta fayl \"{folder}\" papkasiga navbatga qo'yildi",
		"upw.root":    "Bosh papka",
	},
	"en": { // #nosec G101 -- UI labels, not credentials
		"upw.region": "Upload manager", "upw.title": "Uploads",
		"upw.count": "{done}/{total} · {pct}%", "upw.expand": "Show the upload list", "upw.collapse": "Hide the upload list",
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
		"upw.dropped": "{n} files queued for \"{folder}\"",
		"upw.root":    "Top level",
	},
}

func init() {
	for lang, m := range messagesPhase16 {
		for k, v := range m {
			messages[lang][k] = v
		}
	}
}
