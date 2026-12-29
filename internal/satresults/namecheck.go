package satresults

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/nazacd/makonbook-api/internal/platform/claudemodels"
)

// Claude checks names (spec 37.3, D68): a certificate's name less than
// sureName alike to a HolliHop student's is the same person only if Claude
// says so. Its yes counts the result; its no sends it to a person, with its
// reason. Without a checker (no ANTHROPIC_API_KEY) or when it fails, the
// names are matched as before, sure at 0.9.

// sureName is the likeness at and above which a name needs no check.
const sureName = 0.95

// checkMost is how many students alike are asked about for one name.
const checkMost = 3

// namePromptVersion is namePrompt's edition: answers kept from an older one
// are asked again. Raise it whenever namePrompt changes.
const namePromptVersion = 2

// NameVerdict is what a checker said about a certificate's name and a
// HolliHop student.
type NameVerdict struct {
	Same   bool
	Reason string
	// Withheld: nobody was asked, because a student said no to the AI (spec
	// 45.1); a person decides.
	Withheld bool
}

// NameChecker says whether a certificate's name and a HolliHop student's
// are the same person.
type NameChecker interface {
	Same(ctx context.Context, certName, studentName string, groups []string) (NameVerdict, error)
	Model() string
}

// SetNameChecker turns the check on (nil: off).
func (s *Service) SetNameChecker(c NameChecker) { s.names = c }

// DefaultNameModel checks names unless SAT_NAME_MODEL says another: Claude
// Haiku 5.5, quick and cheap enough for every name (the owner's choice).
const DefaultNameModel = "claude-haiku-5-5"

// ClaudeNames checks names with a Claude model, its answer constrained to a
// JSON schema (structured outputs).
type ClaudeNames struct {
	client anthropic.Client
	model  string
}

// NewClaudeNames makes the checker with ANTHROPIC_API_KEY's key; opts are
// for tests (a base URL).
func NewClaudeNames(apiKey, model string, opts ...option.RequestOption) *ClaudeNames {
	if model == "" {
		model = DefaultNameModel
	}
	base := []option.RequestOption{
		option.WithAPIKey(apiKey),
		option.WithRequestTimeout(15 * time.Second),
		option.WithMaxRetries(1),
	}
	return &ClaudeNames{client: anthropic.NewClient(append(base, opts...)...), model: model}
}

// Model is the model the checker asks.
func (c *ClaudeNames) Model() string { return c.model }

var nameSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"same":   map[string]any{"type": "boolean"},
		"reason": map[string]any{"type": "string"},
	},
	"required":             []string{"same", "reason"},
	"additionalProperties": false,
}

// Same asks the model about one name and one student.
func (c *ClaudeNames) Same(ctx context.Context, certName, studentName string, groups []string) (NameVerdict, error) {
	var b strings.Builder
	b.WriteString("<certificate_name>\n")
	b.WriteString(certName)
	b.WriteString("\n</certificate_name>\n<hollihop_name>\n")
	b.WriteString(studentName)
	b.WriteString("\n</hollihop_name>\n")
	if len(groups) > 0 {
		b.WriteString("<hollihop_groups>\n")
		b.WriteString(strings.Join(groups, "\n"))
		b.WriteString("\n</hollihop_groups>\n")
	}
	params := anthropic.BetaMessageNewParams{
		Model:     c.model,
		MaxTokens: 1024,
		System: []anthropic.BetaTextBlockParam{{
			Text:         namePrompt,
			CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
		}},
		Messages: []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(b.String()))},
		OutputConfig: anthropic.BetaOutputConfigParam{
			Effort: anthropic.BetaOutputConfigEffortLow,
			Format: anthropic.BetaJSONOutputFormatParam{Schema: nameSchema},
		},
	}
	msg, err := claudemodels.Shaped(ctx, &c.client, params)
	if err != nil {
		var apiErr *anthropic.Error
		if errors.As(err, &apiErr) {
			return NameVerdict{}, fmt.Errorf("claude: %d %s", apiErr.StatusCode, apiErr.RequestID)
		}
		return NameVerdict{}, fmt.Errorf("claude: %w", err)
	}
	switch msg.StopReason {
	case anthropic.BetaStopReasonRefusal:
		return NameVerdict{}, errors.New("claude: declined")
	case anthropic.BetaStopReasonMaxTokens:
		return NameVerdict{}, errors.New("claude: answer cut off")
	}
	var text strings.Builder
	for _, bl := range msg.Content {
		if t, ok := bl.AsAny().(anthropic.BetaTextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	var a struct {
		Same   bool   `json:"same"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(text.String()), &a); err != nil {
		return NameVerdict{}, fmt.Errorf("claude: answer: %w", err)
	}
	return NameVerdict{Same: a.Same, Reason: strings.TrimSpace(a.Reason)}, nil
}

const namePrompt = `You help an SAT preparation school in Tashkent, Uzbekistan, credit its teachers with their students' SAT scores. A student's SAT certificate from College Board shows the name the student typed when registering, in Latin letters. The school's records (HolliHop) show its students' names as the office typed them: in Uzbek Latin or Cyrillic, sometimes in Russian spelling, sometimes with a patronymic (father's name, often ending in -ovich, -evich, -ovna, -evna, o'g'li, qizi), first and last names in either order, sometimes with only part of a name.

Most of the school's administrators do not type students' names correctly. Expect mistakes in the school's name, often several in one name: letters missed, doubled, swapped or replaced by one that sounds alike (o and a, i and y, e and i, x and kh and h, sh and ch, u and o'), names written the way they sound, names joined or split, the first and last names swapped, a first name shortened or written in its familiar form. Judge by whether both are the same name said aloud or a likely mistyping of it, not by exact spelling. The certificate's name is usually spelled with more care.

Decide whether the certificate's name and the school's name are the same person's name.

Count as the same:
- transliterations of one name: Rakhmatov, Rahmatov, Raxmatov, Рахматов; Shakhzoda, Shahzoda, Шахзода; Yusupov, Iusupov, Юсупов; Abdullaev, Abdullayev; Ozodova, Azodova; Khurshida, Xurshida;
- the same names in another order, with or without a patronymic or a middle name, or with one name shortened the way people shorten it (Muhammadaziz, Muhammad Aziz; Abdulloh, Abdullah);
- an administrator's typing mistakes, even several, in what is still recognisably the same name: Shahriyor, Shaxriyor, Shakhriyar, Sharhiyor; Muhammadali, Mukhamadali, Muhamadali; Dilnoza, Dilnaza, Dilnozaa; Nodirbek, Nodribek; Tursunov, Tusrunov, Tursunof.

Count as different:
- a different first name, even if the last name is the same (brothers and sisters often study at the same school);
- a different last name, beyond spelling (Karimov and Kamilov are different);
- a name that shares only one common part (Aziz Karimov and Aziz Rakhimov).

Mistyping is not a different name: a first name that only looks different because of an administrator's mistakes is the same first name. When you are still unsure, answer that they are not the same: a person will then look at it. The groups, when given, are the school groups the student was in; they are context, not proof. Give a short reason a school administrator can read, in English.`
