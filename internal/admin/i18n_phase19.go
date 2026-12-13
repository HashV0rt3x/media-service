package admin

// UI strings of Phase 19 (the Oqim design) for the users, API keys, webhooks, audit and account
// pages, merged into messages at start-up.
var messagesPhase19 = map[string]map[string]string{ // #nosec G101 -- UI labels, not credentials
	"uz": { // #nosec G101 -- UI labels, not credentials
		"common.all_tenants": "Barcha tenantlar",
		"time.hours_left":    "%d soat qoldi", "time.minutes_left": "%d daqiqa qoldi",
		"users.invite_link": "Taklif havolasi yaratish", "users.open": "Ochish", "users.2fa_pending": "Kutilmoqda",
		"keys.new": "Yangi kalit", "compat.new": "Moslik API tokeni", "keys.key": "Kalit", "keys.type": "Turi",
		"keys.type_api": "API kalit", "keys.type_compat": "Moslik API",
		"keys.domains":      "Embed uchun ruxsat etilgan saytlar",
		"keys.domains_help": "Pleyer faqat shu saytlarda ochiladi. API kalitlarni hech qachon brauzer kodiga qo'ymang.",
		"keys.domains_none": "Hozircha hech bir sayt yo'q — pleyer hech qayerga joylashtirilmaydi.",
		"keys.domains_edit": "Tenant sahifasida o'zgartirish", "keys.domains_ask": "Saytlar ro'yxatini platforma admini o'zgartiradi.",
		"webhooks.signed": "HMAC-SHA256 imzo", "webhooks.basic": "Basic auth", "webhooks.response": "Javob",
		"audit.who": "Kim", "audit.result": "Natija", "audit.ok": "OK", "audit.failed": "Xato", "audit.period": "Davr",
		"audit.all_time": "Hammasi", "audit.today": "Bugun", "audit.days7": "7 kun", "audit.days30": "30 kun",
		"audit.kept":      "Panel orqali yozuvlarni o'zgartirib ham, o'chirib ham bo'lmaydi.",
		"account.session": "Joriy sessiya", "account.session_idle": "%d daqiqa faolsizlikdan keyin tugaydi.",
	},
	"en": { // #nosec G101 -- UI labels, not credentials
		"common.all_tenants": "All tenants",
		"time.hours_left":    "%d h left", "time.minutes_left": "%d min left",
		"users.invite_link": "Create an invite link", "users.open": "Open", "users.2fa_pending": "Pending",
		"keys.new": "New key", "compat.new": "Compatibility token", "keys.key": "Key", "keys.type": "Type",
		"keys.type_api": "API key", "keys.type_compat": "Compatibility API",
		"keys.domains":      "Sites allowed to embed",
		"keys.domains_help": "The player opens on these sites only. Never put API keys in browser code.",
		"keys.domains_none": "No sites yet — the player cannot be embedded anywhere.",
		"keys.domains_edit": "Change on the tenant page", "keys.domains_ask": "A platform admin changes the list of sites.",
		"webhooks.signed": "HMAC-SHA256 signed", "webhooks.basic": "Basic auth", "webhooks.response": "Response",
		"audit.who": "Who", "audit.result": "Result", "audit.ok": "OK", "audit.failed": "Failed", "audit.period": "Period",
		"audit.all_time": "All time", "audit.today": "Today", "audit.days7": "7 days", "audit.days30": "30 days",
		"audit.kept":      "Records cannot be changed or deleted from the panel.",
		"account.session": "This session", "account.session_idle": "Ends after %d minutes without activity.",
	},
}

func init() {
	for lang, m := range messagesPhase19 {
		for k, v := range m {
			messages[lang][k] = v
		}
	}
}
