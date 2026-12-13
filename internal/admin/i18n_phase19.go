package admin

import (
	"fmt"
	"time"
)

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
		"common.open": "Ochish", "ov.upload": "Video yuklash", "ov.failures": "Xatolar", "ov.last24h": "oxirgi 24 soatda",
		"ov.ready_n": "%d tayyor", "ov.running_n": "%d ishlanmoqda", "ov.storage_note": "asl fayllar %s · HLS %s",
		"ov.jobs":         "Navbat va xatolar",
		"ov.jobs_summary": "Navbatda: %d · Ishlanmoqda: %d · Keyinroq: %d",
		"ov.transcoding":  "Transkodlanmoqda", "ov.waiting_worker": "Transkodlash navbatida", "ov.uploading": "Yuklanmoqda",
		"ov.failed": "Xato", "ov.all_good": "Navbat bo'sh, oxirgi 24 soatda xato yo'q.", "ov.all_failures": "Barcha xatolar",
		"ov.activity": "So'nggi faoliyat",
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
		"common.open": "Open", "ov.upload": "Upload videos", "ov.failures": "Failures", "ov.last24h": "in the last 24 hours",
		"ov.ready_n": "%d ready", "ov.running_n": "%d running", "ov.storage_note": "sources %s · HLS %s",
		"ov.jobs":         "Queue and failures",
		"ov.jobs_summary": "Waiting: %d · Running: %d · Later: %d",
		"ov.transcoding":  "Transcoding", "ov.waiting_worker": "Waiting for transcoding", "ov.uploading": "Uploading",
		"ov.failed": "Failed", "ov.all_good": "The queue is empty and nothing failed in the last 24 hours.", "ov.all_failures": "All failures",
		"ov.activity": "Recent activity",
	},
}

func init() {
	for lang, m := range messagesPhase19 {
		for k, v := range m {
			messages[lang][k] = v
		}
	}
}

var (
	weekdaysUz = [...]string{"Yakshanba", "Dushanba", "Seshanba", "Chorshanba", "Payshanba", "Juma", "Shanba"}
	monthsUz   = [...]string{"yanvar", "fevral", "mart", "aprel", "may", "iyun", "iyul", "avgust", "sentabr", "oktabr", "noyabr", "dekabr"}
)

// longDate is a day the way a page heading names it, in the panel's time zone:
// "Shanba, 12-dekabr" or "Saturday, 12 December".
func longDate(lang string, t time.Time) string {
	t = t.In(displayLoc)
	if lang == "uz" {
		return fmt.Sprintf("%s, %d-%s", weekdaysUz[t.Weekday()], t.Day(), monthsUz[t.Month()-1])
	}
	return t.Format("Monday, 2 January")
}

// shortTime is t the way a short list shows it: the time alone on the day of now, else the date.
func shortTime(t, now time.Time) string {
	t, now = t.In(displayLoc), now.In(displayLoc)
	if y, m, d := t.Date(); y == now.Year() && m == now.Month() && d == now.Day() {
		return t.Format("15:04")
	}
	return t.Format("2006-01-02")
}
