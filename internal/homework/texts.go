package homework

import (
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"
)

// Every word the parents are told about homework (spec 43.4), in one place:
// the SMS, the parents' Telegram bot and the app's notice, in Uzbek (Latin)
// and Russian (and English for the app's list). Drafts for the owner to
// approve. The SMS keeps to plain ASCII letters in Uzbek (an apostrophe,
// not ‘), so an Uzbek SMS is one GSM-7 message; a Russian one is Cyrillic
// (UCS-2, about two messages).

// Languages of the SMS (PARENT_SMS_LANG) and of the bot.
const (
	LangUz   = "uz"
	LangRu   = "ru"
	LangBoth = "both"
)

var monthsUz = [...]string{"yanvar", "fevral", "mart", "aprel", "may", "iyun", "iyul", "avgust", "sentabr", "oktabr", "noyabr", "dekabr"}
var monthsRu = [...]string{"января", "февраля", "марта", "апреля", "мая", "июня", "июля", "августа", "сентября", "октября", "ноября", "декабря"}

// DayUz and DayRu are a date as each language says it: "24-dekabr", "24 декабря".
func DayUz(d time.Time) string { return strconv.Itoa(d.Day()) + "-" + monthsUz[d.Month()-1] }
func DayRu(d time.Time) string { return strconv.Itoa(d.Day()) + " " + monthsRu[d.Month()-1] }

// properName is a first name as it is written (HolliHop keeps some in capitals).
func properName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || s != strings.ToUpper(s) {
		return s
	}
	r := []rune(s)
	return string(r[0]) + strings.ToLower(string(r[1:]))
}

// SMS ------------------------------------------------------------------------

// SMSUz and SMSRu: the child's first name, the group, the date.
const (
	SMSUz = "SAT MAKON: %s %s kungi %s darsiga uy vazifasini bajarmagan. Iltimos, unga yordam bering."
	SMSRu = "SAT MAKON: %s не сделал(а) домашнее задание к уроку %s %s. Пожалуйста, поддержите ребёнка."
)

// SMSText is the alert's SMS in lang (uz, ru or both, Uzbek first).
func SMSText(lang, child, group string, day time.Time) string {
	child = properName(child)
	uz := fmt.Sprintf(SMSUz, child, DayUz(day), group)
	ru := fmt.Sprintf(SMSRu, child, group, DayRu(day))
	switch lang {
	case LangRu:
		return ru
	case LangBoth:
		return uz + "\n" + ru
	}
	return uz
}

// SMSVars are a Playmobile template's variables (PLAYMOBILE_PARENT_TEMPLATE_ID):
// the template approved there says the same with {name}, {group} and {date}.
func SMSVars(lang, child, group string, day time.Time) map[string]string {
	d := DayUz(day)
	if lang == LangRu {
		d = DayRu(day)
	}
	return map[string]string{"name": properName(child), "group": group, "date": d}
}

// Telegram (Telegram's HTML) -------------------------------------------------

// TelegramText is the alert in the bot's language of the chat.
func TelegramText(lang, child, group string, day time.Time) string {
	child, group = html.EscapeString(properName(child)), html.EscapeString(group)
	if lang == LangRu {
		return fmt.Sprintf("<b>Домашнее задание не выполнено</b>\n%s не сделал(а) домашнее задание к уроку <b>%s</b> %s. "+
			"Пожалуйста, поддержите ребёнка и посмотрите задание вместе.\n\nSAT MAKON", child, group, DayRu(day))
	}
	return fmt.Sprintf("<b>Uy vazifasi bajarilmagan</b>\n%s %s kungi <b>%s</b> darsiga uy vazifasini bajarmagan. "+
		"Iltimos, unga yordam bering va vazifani birga ko‘rib chiqing.\n\nSAT MAKON", child, DayUz(day), group)
}

// The bot's own words, by language.
var botWords = map[string]map[string]string{
	LangUz: {
		"start": "Assalomu alaykum! Bu SAT MAKON ota-onalar boti. Farzandingiz uy vazifasini bajarmagan kuni shu yerga xabar yuboramiz.\n\n" +
			"Boshlash uchun pastdagi tugma bilan telefon raqamingizni yuboring (o‘quv markazida yozilgan raqam).",
		"share":     "Raqamimni yuborish",
		"other":     "Русский язык",
		"linked":    "Rahmat! Raqamingiz bog‘landi. Farzandingiz: %s. Xabarlar shu yerga keladi.\n\nTo‘xtatish uchun: /stop",
		"not_found": "Bu raqam bo‘yicha farzand topilmadi. Iltimos, o‘quv markazidan raqamingizni yozib qo‘yishlarini so‘rang va qayta yuboring.",
		"not_own":   "Iltimos, o‘zingizning raqamingizni pastdagi tugma bilan yuboring.",
		"stopped":   "Xabarlar to‘xtatildi. Qayta ulash uchun: /start",
		"help":      "Raqamingizni yuborish uchun pastdagi tugmani bosing. Tilni almashtirish: /lang",
	},
	LangRu: {
		"start": "Здравствуйте! Это бот SAT MAKON для родителей. Если ваш ребёнок не выполнит домашнее задание, мы напишем вам сюда.\n\n" +
			"Чтобы начать, отправьте свой номер телефона кнопкой ниже (номер, записанный в учебном центре).",
		"share":     "Отправить мой номер",
		"other":     "O‘zbek tili",
		"linked":    "Спасибо! Номер привязан. Ваш ребёнок: %s. Сообщения будут приходить сюда.\n\nЧтобы отключить: /stop",
		"not_found": "По этому номеру ребёнок не найден. Пожалуйста, попросите учебный центр записать ваш номер и отправьте его снова.",
		"not_own":   "Пожалуйста, отправьте свой номер кнопкой ниже.",
		"stopped":   "Сообщения отключены. Чтобы подключить снова: /start",
		"help":      "Чтобы отправить номер, нажмите кнопку ниже. Сменить язык: /lang",
	},
}

// BotWord is one of the bot's texts in a language (Uzbek by default).
func BotWord(lang, key string) string {
	if w, ok := botWords[lang]; ok {
		return w[key]
	}
	return botWords[LangUz][key]
}

// App (spec 39.6) ------------------------------------------------------------

// AppTexts are the app's notice: title and body in Uzbek, Russian and English.
func AppTexts(child, group string, day time.Time) (uzTitle, uzBody, ruTitle, ruBody, enTitle, enBody string) {
	return child + ": uy vazifasi bajarilmagan", group + ", " + DayUz(day),
		child + ": домашнее задание не выполнено", group + ", " + DayRu(day),
		child + " didn't do the homework", group + ", " + day.Format("2 January")
}
