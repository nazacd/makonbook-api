package homework

import (
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/nazacd/makonbook-api/internal/push"
	"github.com/nazacd/makonbook-api/internal/satresults"
)

// Every word the parents are told of homework not done and of an absence
// (spec 43.4), in one place: the SMS, the parents' Telegram bot and the app's
// notice, in Uzbek (Latin) and Russian (and English for the app's list). An
// Uzbek SMS keeps to plain ASCII (an apostrophe, not ‘) and to 160
// characters, whatever the names, so it is one GSM-7 message; a Russian one
// is Cyrillic (UCS-2, about two messages).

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

// Lesson is the lesson an alert is about.
type Lesson struct {
	Group   string
	Subject satresults.Subject // "" when the group doesn't say: its name stands for it
	Day     time.Time
}

// subjects are what each language calls a subject, in a sentence
// ("matematika darsi", "урок математики") and alone.
var subjects = map[satresults.Subject]struct{ uz, ru, uzTitle, ruTitle, en string }{
	satresults.Math:    {"matematika", "математики", "Matematika", "Математика", "Math"},
	satresults.English: {"ingliz tili", "английского языка", "Ingliz tili", "Английский язык", "English"},
}

// named says the lesson in a sentence, in Uzbek and Russian: by its subject
// (said), else by its group's name.
func (l Lesson) named() (uz, ru string, said bool) {
	if s, ok := subjects[l.Subject]; ok {
		return s.uz, s.ru, true
	}
	return l.Group, l.Group, false
}

// SMS ------------------------------------------------------------------------

// The SMS by kind: the child's first name, the date and the lesson (its
// subject, else its group) in Uzbek; the name, the lesson and the date in
// Russian.
const (
	HomeworkSMSUz = "SAT MAKON: %s %s kungi %s darsiga uy vazifasini bajarmagan. Iltimos, nazorat qiling."
	HomeworkSMSRu = "SAT MAKON: %s не сделал(а) домашнее задание к уроку %s %s. Пожалуйста, проконтролируйте."
	AbsenceSMSUz  = "SAT MAKON: %s %s kuni %s darsiga kelmadi. Iltimos, nazorat qiling."
	AbsenceSMSRu  = "SAT MAKON: %s не был(а) на уроке %s %s. Пожалуйста, проконтролируйте."
)

// The most characters of a name and of a group's name in an Uzbek SMS: with
// them the longest text is within 160.
const (
	smsNameMax  = 30
	smsGroupMax = 40
)

// smsVars are the child's name, the lesson and the date as an SMS in lang
// says them.
func smsVars(lang, child string, l Lesson) (name, lesson, day string) {
	child = properName(child)
	uz, ru, said := l.named()
	if lang == LangRu {
		return child, ru, DayRu(l.Day)
	}
	name, ok := plain(child, smsNameMax)
	if !ok || name == "" {
		name = "Farzandingiz" // "your child": the name has letters an SMS can't
	}
	if !said {
		uz, _ = plain(l.Group, smsGroupMax)
	}
	return name, uz, DayUz(l.Day)
}

// SMSText is an alert's SMS in lang (uz, ru or both, Uzbek first).
func SMSText(kind, lang, child string, l Lesson) string {
	uzText, ruText := HomeworkSMSUz, HomeworkSMSRu
	if kind == KindAbsence {
		uzText, ruText = AbsenceSMSUz, AbsenceSMSRu
	}
	name, lesson, day := smsVars(LangUz, child, l)
	uz := fmt.Sprintf(uzText, name, day, lesson)
	name, lesson, day = smsVars(LangRu, child, l)
	ru := fmt.Sprintf(ruText, name, lesson, day)
	switch lang {
	case LangRu:
		return ru
	case LangBoth:
		return uz + "\n" + ru
	}
	return uz
}

// SMSVars are the variables of a Playmobile template of either kind
// (PLAYMOBILE_PARENT_TEMPLATE_ID, PLAYMOBILE_ABSENCE_TEMPLATE_ID): the
// template approved there says the same with {name}, {subject} and {date}.
func SMSVars(lang, child string, l Lesson) map[string]string {
	name, lesson, day := smsVars(lang, child, l)
	return map[string]string{"name": name, "subject": lesson, "date": day}
}

// latin is the Latin of Cyrillic letters (Uzbek's and Russian's), as names
// are written in Uzbek; apostrophes of every kind become the plain one.
var latin = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "yo", 'ж': "j", 'з': "z", 'и': "i", 'й': "y", 'к': "k",
	'л': "l", 'м': "m", 'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t", 'у': "u", 'ф': "f", 'х': "x", 'ц': "ts",
	'ч': "ch", 'ш': "sh", 'щ': "sh", 'ъ': "'", 'ы': "i", 'ь': "", 'э': "e", 'ю': "yu", 'я': "ya", 'ў': "o'", 'қ': "q", 'ғ': "g'", 'ҳ': "h",
	'‘': "'", '’': "'", 'ʻ': "'", 'ʼ': "'", '`': "'", '´': "'", '–': "-", '—': "-", 'ı': "i", '\u00a0': " ",
}

// plain is s in the characters that cost one place each in a GSM-7 SMS (the
// ASCII ones, without the few GSM-7 escapes or lacks), cut to limit. ok is
// false when a character had to be left out.
func plain(s string, limit int) (out string, ok bool) {
	ok = true
	var b strings.Builder
	for _, r := range norm.NFC.String(s) {
		lower := unicode.ToLower(r)
		if to, known := latin[lower]; known {
			if lower != r && to != "" {
				to = strings.ToUpper(to[:1]) + to[1:]
			}
			b.WriteString(to)
			continue
		}
		if r > unicode.MaxASCII { // é, ö, ş: the letter without its mark
			r = []rune(norm.NFD.String(string(r)))[0]
		}
		if r < ' ' || r > '~' || strings.ContainsRune("[]^`{|}~\\", r) {
			ok = false
			continue
		}
		b.WriteRune(r)
	}
	out = strings.Join(strings.Fields(b.String()), " ")
	if len(out) > limit {
		out = strings.TrimSpace(out[:limit])
	}
	return out, ok
}

// Telegram (Telegram's HTML) -------------------------------------------------

// TelegramText is an alert in the bot's language of the chat: the subject,
// and the group beside it.
func TelegramText(kind, lang, child string, l Lesson) string {
	child, group := html.EscapeString(properName(child)), html.EscapeString(l.Group)
	uz, ru, said := l.named()
	uz, ru = "<b>"+html.EscapeString(uz)+"</b> darsiga", "<b>"+html.EscapeString(ru)+"</b>"
	if said {
		uz, ru = uz+" ("+group+" guruhi)", ru+" (группа "+group+")"
	}
	switch {
	case kind == KindAbsence && lang == LangRu:
		return fmt.Sprintf("<b>Пропуск урока</b>\n%s не был(а) на уроке %s %s. Пожалуйста, проконтролируйте.\n\nSAT MAKON", child, ru, DayRu(l.Day))
	case kind == KindAbsence:
		return fmt.Sprintf("<b>Darsga kelmadi</b>\n%s %s kuni %s kelmadi. Iltimos, nazorat qiling.\n\nSAT MAKON", child, DayUz(l.Day), uz)
	case lang == LangRu:
		return fmt.Sprintf("<b>Домашнее задание не выполнено</b>\n%s не сделал(а) домашнее задание к уроку %s %s. "+
			"Пожалуйста, проконтролируйте.\n\nSAT MAKON", child, ru, DayRu(l.Day))
	}
	return fmt.Sprintf("<b>Uy vazifasi bajarilmagan</b>\n%s %s kungi %s uy vazifasini bajarmagan. Iltimos, nazorat qiling.\n\nSAT MAKON",
		child, DayUz(l.Day), uz)
}

// The bot's own words, by language.
var botWords = map[string]map[string]string{
	LangUz: {
		"start": "Assalomu alaykum! Bu SAT MAKON ota-onalar boti. Farzandingiz darsga kelmagan yoki uy vazifasini bajarmagan kuni shu yerga xabar yuboramiz.\n\n" +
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
		"start": "Здравствуйте! Это бот SAT MAKON для родителей. Если ваш ребёнок пропустит урок или не выполнит домашнее задание, мы напишем вам сюда.\n\n" +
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

// AppTexts are the app's notice in Uzbek, Russian and English: the child in
// the title; the subject with the group, and the day, in the body.
func AppTexts(kind, child string, l Lesson) (uz, ru, en push.Text) {
	uz.Body, ru.Body, en.Body = l.Group, l.Group, l.Group
	if s, ok := subjects[l.Subject]; ok {
		group := " (" + l.Group + ")"
		uz.Body, ru.Body, en.Body = s.uzTitle+group, s.ruTitle+group, s.en+group
	}
	uz.Body += ", " + DayUz(l.Day)
	ru.Body += ", " + DayRu(l.Day)
	en.Body += ", " + l.Day.Format("2 January")
	if kind == KindAbsence {
		uz.Title, ru.Title, en.Title = child+" darsga kelmadi", child+": пропуск урока", child+" missed a class"
		return uz, ru, en
	}
	uz.Title, ru.Title, en.Title = child+": uy vazifasi bajarilmagan", child+": домашнее задание не выполнено", child+" didn't do the homework"
	return uz, ru, en
}
