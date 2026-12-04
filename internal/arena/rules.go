// Package arena is the Arena (spec 32): head-to-head SAT duels, live, for
// students (free accounts included) and teachers. Two seats answer the same
// questions at the same time; a right answer is worth 100 and up to 50 more
// for speed; ranked matches move an Elo rating per subject. The engine runs
// in the API process (one at a time: spec 32.9) and streams every change to
// the players and spectators as server-sent events.
package arena

import (
	"math"
	"strings"
)

// Subjects.
var Subjects = []string{"math", "english"}

// Format is a time control: how many questions, how long each, and how hard.
type Format struct {
	Code      string         `json:"code"`
	Name      string         `json:"name"`
	Blurb     string         `json:"blurb"`
	Questions int            `json:"questions"`
	Seconds   int            `json:"seconds"`
	Mix       map[string]int `json:"-"`
}

// Formats, as the lobby lists them. Custom (rooms and bots only) is any count
// and time, with the difficulties mixed.
var Formats = []Format{
	{Code: "bullet", Name: "Bullet", Blurb: "Fast, mostly easy", Questions: 7, Seconds: 30, Mix: map[string]int{"easy": 5, "medium": 2}},
	{Code: "blitz", Name: "Blitz", Blurb: "Balanced mix", Questions: 5, Seconds: 60, Mix: map[string]int{"easy": 1, "medium": 3, "hard": 1}},
	{Code: "rapid", Name: "Rapid", Blurb: "Hard, deliberate", Questions: 3, Seconds: 120, Mix: map[string]int{"medium": 1, "hard": 2}},
}

const (
	FormatCustom = "custom"
	MinQuestions = 1
	MaxQuestions = 15
	MinSeconds   = 10
	MaxSeconds   = 300
	StartRating  = 1000
)

// FormatOf is a standard format by code.
func FormatOf(code string) (Format, bool) {
	for _, f := range Formats {
		if f.Code == code {
			return f, true
		}
	}
	return Format{}, false
}

// mixFor is how many questions of each difficulty a match of n questions in
// format asks for: the format's own mix, or (custom) an even spread.
func mixFor(format string, n int) map[string]int {
	if f, ok := FormatOf(format); ok && f.Questions == n {
		return f.Mix
	}
	mix := map[string]int{}
	order := []string{"easy", "medium", "hard"}
	for i := range n {
		mix[order[i%3]]++
	}
	return mix
}

// Match kinds.
const (
	KindRanked   = "ranked"
	KindCasual   = "casual"
	KindBot      = "bot"
	KindFriendly = "friendly"
	KindCup      = "cup"
)

// Tier is the name of a rating's band.
func Tier(rating int) string {
	switch {
	case rating >= 1700:
		return "master"
	case rating >= 1500:
		return "diamond"
	case rating >= 1300:
		return "platinum"
	case rating >= 1100:
		return "gold"
	case rating >= 900:
		return "silver"
	default:
		return "bronze"
	}
}

// EloDelta is a rating's change after a match against opponent: score 1 a
// win, 0.5 a draw, 0 a loss. K is 48 for a player's first ten ranked
// matches, then 32.
func EloDelta(rating, opponent int, score float64, games int) int {
	k := 32.0
	if games < 10 {
		k = 48
	}
	expected := 1 / (1 + math.Pow(10, float64(opponent-rating)/400))
	return int(math.Round(k * (score - expected)))
}

// Points for an answer: 100 for a right one and up to 50 more the faster it
// came, falling evenly to nothing at the time limit; a wrong or missing
// answer scores 0.
func Points(correct bool, ms, limitMs int) int {
	if !correct || limitMs <= 0 {
		return 0
	}
	f := 1 - float64(ms)/float64(limitMs)
	f = math.Max(0, math.Min(1, f))
	return int(math.Round(100 + 50*f))
}

// shortName is "Madina K.".
func shortName(first, last string) string {
	first, last = strings.TrimSpace(first), strings.TrimSpace(last)
	if r := []rune(last); len(r) > 0 {
		return first + " " + strings.ToUpper(string(r[0])) + "."
	}
	return first
}

// Bot is an opponent the server plays: a made-up local name and a rating per
// subject, which decides how often and how fast it answers right. Bot matches
// are casual.
type Bot struct {
	Code    string `json:"code"`
	Name    string `json:"name"`
	Math    int    `json:"math"`
	English int    `json:"english"`
}

// RatingIn is the bot's rating in a subject.
func (b Bot) RatingIn(subject string) int {
	if subject == "english" {
		return b.English
	}
	return b.Math
}

// Bots, weakest to strongest. The names are made up.
var Bots = []Bot{
	{"bot-sardor", "Sardor Qodirov", 720, 760},
	{"bot-malika", "Malika Tursunova", 760, 820},
	{"bot-jasur", "Jasur Ergashev", 800, 740},
	{"bot-nilufar", "Nilufar Rahimova", 830, 880},
	{"bot-bekzod", "Bekzod Hamidov", 870, 810},
	{"bot-dilnoza", "Dilnoza Saidova", 900, 950},
	{"bot-otabek", "Otabek Yusupov", 930, 890},
	{"bot-shahzoda", "Shahzoda Karimova", 950, 1000},
	{"bot-ulugbek", "Ulug‘bek Nazarov", 980, 940},
	{"bot-madina", "Madina Abdullayeva", 1000, 1020},
	{"bot-javohir", "Javohir Islomov", 1020, 980},
	{"bot-sevara", "Sevara Mirzayeva", 1040, 1070},
	{"bot-azizbek", "Azizbek Tojiboyev", 1060, 1030},
	{"bot-kamola", "Kamola Usmonova", 1080, 1110},
	{"bot-timur", "Timur Alimov", 1110, 1060},
	{"bot-zarina", "Zarina Xolmatova", 1130, 1160},
	{"bot-sherzod", "Sherzod Rasulov", 1160, 1120},
	{"bot-mohira", "Mohira Ismoilova", 1190, 1210},
	{"bot-akmal", "Akmal Jo‘rayev", 1220, 1180},
	{"bot-gulnoza", "Gulnoza Sobirova", 1250, 1280},
	{"bot-doston", "Doston Mahmudov", 1290, 1240},
	{"bot-feruza", "Feruza Qosimova", 1320, 1350},
	{"bot-ravshan", "Ravshan Olimov", 1360, 1300},
	{"bot-laylo", "Laylo Hasanova", 1400, 1420},
	{"bot-ilhom", "Ilhom Valiyev", 1440, 1390},
	{"bot-nodira", "Nodira Ahmedova", 1480, 1500},
	{"bot-firdavs", "Firdavs Ortiqov", 1530, 1470},
	{"bot-muslima", "Muslima Yo‘ldosheva", 1570, 1590},
	{"bot-bobur", "Bobur Sultonov", 1620, 1560},
	{"bot-oydin", "Oydin Rustamova", 1680, 1700},
}

// BotByCode finds a bot.
func BotByCode(code string) (Bot, bool) {
	for _, b := range Bots {
		if b.Code == code {
			return b, true
		}
	}
	return Bot{}, false
}

// nearestBot is the bot whose rating in subject is closest to rating.
func nearestBot(subject string, rating int) Bot {
	best := Bots[0]
	for _, b := range Bots[1:] {
		if abs(b.RatingIn(subject)-rating) < abs(best.RatingIn(subject)-rating) {
			best = b
		}
	}
	return best
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// difficultyRating is roughly the rating of a player who gets half the
// questions of a difficulty right: what a bot's chances are measured against.
var difficultyRating = map[string]int{"easy": 850, "medium": 1050, "hard": 1250, "": 1050}

// botChance is how likely a bot of rating answers a question of difficulty
// right, between 15 % and 95 %.
func botChance(rating int, difficulty string) float64 {
	p := 1 / (1 + math.Pow(10, float64(difficultyRating[difficulty]-rating)/400))
	return math.Max(0.15, math.Min(0.95, p))
}

// botPace is the share of the time limit a bot takes, from u in [0, 1): easy
// questions fast, hard ones slow, stronger bots faster.
func botPace(rating int, difficulty string, u float64) float64 {
	lo, hi := 0.35, 0.75
	switch difficulty {
	case "easy":
		lo, hi = 0.2, 0.55
	case "hard":
		lo, hi = 0.45, 0.9
	}
	f := (lo + (hi-lo)*u) * (1 + float64(1050-rating)/2500)
	return math.Max(0.08, math.Min(0.95, f))
}
