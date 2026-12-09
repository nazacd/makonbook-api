package satresults

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	db "github.com/nazacd/makonbook-api/internal/satresults/satresultsdb"
)

// The results group's history (spec 37.6): its files, each with the message
// it came in, and what a person read off the pictures. A folder holds
// manifest.json and the files it names; nothing of it is in the repository.

// Manifest is manifest.json.
type Manifest struct {
	ChatID int64          `json:"chat_id"` // the group's Bot API id (-100…)
	Items  []ManifestItem `json:"items"`
}

// ManifestItem is one file of one message.
type ManifestItem struct {
	MessageID  int64    `json:"message_id"`
	Topic      string   `json:"topic"`
	SenderID   int64    `json:"sender_id"`
	SenderName string   `json:"sender_name"`
	Caption    string   `json:"caption"`
	PostedAt   string   `json:"posted_at"` // "2026-03-30T18:04:05", school time
	File       string   `json:"file"`      // relative to the folder
	Name       string   `json:"name"`      // the file's name as it was sent
	Mime       string   `json:"mime"`
	Read       *Reading `json:"read"` // a picture: what a person read off it
	// Problems: what a person found edited on a picture (it is rejected).
	Problems []string `json:"problems"`
}

// Reading is a picture as a person read it. Name is "" when it shows none;
// a section it doesn't show is 0.
type Reading struct {
	Name           string `json:"name"`
	TestDate       string `json:"test_date"` // "2026-03-14"
	Total          int    `json:"total"`
	ReadingWriting int    `json:"reading_writing"`
	Math           int    `json:"math"`
	Locator        string `json:"record_locator"`
}

// ImportSummary is what an import did.
type ImportSummary struct {
	Files      int
	Before     int            // taken by an earlier import
	Posts      map[string]int // the others, by post outcome
	Statuses   map[string]int // the results' statuses after the import
	BySender   int            // pictures with no name credited to the sender's teacher
	NoTeacher  int            // pictures with no name from an account with no known teacher
	Unreadable []int64        // messages whose PDF couldn't be read
}

// Import loads a history folder: every file is checked first and nothing is
// stored unless all of it passes; then HolliHop is read (progress is told
// 0 files done once it is). PDFs go first, then the pictures with a
// name; then each account's teacher is worked out from them, and the
// pictures with no name are credited to it. Importing the same folder
// again changes nothing.
func (s *Service) Import(ctx context.Context, folder string, loc *time.Location, progress func(done, total int)) (ImportSummary, error) {
	raw, err := os.ReadFile(filepath.Join(folder, "manifest.json")) //nolint:gosec // the operator names the folder
	if err != nil {
		return ImportSummary{}, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return ImportSummary{}, fmt.Errorf("manifest.json: %w", err)
	}
	certs, err := m.certificates(folder, loc)
	if err != nil {
		return ImportSummary{}, err
	}

	// PDFs, then the pictures with a name, then the ones without.
	nameless := func(c Certificate) bool { return c.Read != nil && strings.TrimSpace(c.Read.Name) == "" }
	order := func(c Certificate) int {
		switch {
		case c.Read == nil:
			return 0
		case !nameless(c):
			return 1
		}
		return 2
	}
	slices.SortStableFunc(certs, func(a, b Certificate) int {
		if d := order(a) - order(b); d != 0 {
			return d
		}
		return a.PostedAt.Compare(b.PostedAt)
	})

	// HolliHop first, outside any transaction: the whole of it takes a
	// minute or two.
	if _, err := s.lib.get(ctx, false); err != nil {
		return ImportSummary{}, fmt.Errorf("read HolliHop: %w", err)
	}
	if progress != nil {
		progress(0, len(certs))
	}

	sum := ImportSummary{Posts: map[string]int{}, Statuses: map[string]int{}}
	var teachers map[int64]SenderTeacher
	for i, c := range certs {
		if nameless(c) {
			if teachers == nil {
				if err := s.LearnSenders(ctx); err != nil {
					return sum, err
				}
				if teachers, err = s.SenderTeachers(ctx); err != nil {
					return sum, err
				}
			}
			if t, ok := teachers[c.SenderID]; ok {
				c.Teacher = &t
			}
		}
		got, err := s.Ingest(ctx, c)
		if err != nil {
			return sum, fmt.Errorf("message %d (%s): %w", c.MessageID, c.Name, err)
		}
		if progress != nil && ((i+1)%25 == 0 || i+1 == len(certs)) {
			progress(i+1, len(certs))
		}
		sum.Files++
		if got.Before {
			sum.Before++
			continue
		}
		sum.Posts[got.Post]++
		if got.Post == PostUnreadable {
			sum.Unreadable = append(sum.Unreadable, c.MessageID)
		}
		if nameless(c) && got.Post == PostNew {
			if c.Teacher != nil {
				sum.BySender++
			} else {
				sum.NoTeacher++
			}
		}
	}
	counts, err := s.statusCounts(ctx)
	if err != nil {
		return sum, err
	}
	sum.Statuses = counts
	return sum, nil
}

// certificates checks the manifest and reads its files.
func (m Manifest) certificates(folder string, loc *time.Location) ([]Certificate, error) {
	if m.ChatID == 0 {
		return nil, errors.New("manifest.json: chat_id is missing")
	}
	var problems []string
	bad := func(i int, f string, a ...any) {
		problems = append(problems, fmt.Sprintf("item %d (message %d): %s", i+1, m.Items[i].MessageID, fmt.Sprintf(f, a...)))
	}
	seen := map[string]bool{}
	out := make([]Certificate, 0, len(m.Items))
	for i, it := range m.Items {
		key := fmt.Sprintf("%d/%s", it.MessageID, it.File)
		switch {
		case it.MessageID <= 0:
			bad(i, "message_id is missing")
			continue
		case it.File == "" || filepath.IsAbs(it.File) || strings.Contains(it.File, ".."):
			bad(i, "file %q isn't a path in the folder", it.File)
			continue
		case seen[key]:
			bad(i, "listed twice")
			continue
		}
		seen[key] = true
		posted, err := time.ParseInLocation("2006-01-02T15:04:05", it.PostedAt, loc)
		if err != nil {
			bad(i, "posted_at %q isn't a time like 2026-03-30T18:04:05", it.PostedAt)
			continue
		}
		data, err := os.ReadFile(filepath.Join(folder, it.File)) //nolint:gosec // checked above to stay in the folder
		if err != nil {
			bad(i, "%v", err)
			continue
		}
		if len(data) > MaxFileSize {
			bad(i, "the file is larger than %d MB", MaxFileSize>>20)
			continue
		}
		c := Certificate{Source: SourceImport, ChatID: m.ChatID, MessageID: it.MessageID, Topic: it.Topic,
			SenderID: it.SenderID, SenderName: it.SenderName, Caption: it.Caption, PostedAt: posted,
			Name: it.Name, Mime: it.Mime, Data: data, Problems: it.Problems}
		if c.Name == "" {
			c.Name = filepath.Base(it.File)
		}
		pdf := it.Mime == "application/pdf"
		switch {
		case pdf && it.Read != nil:
			bad(i, "a PDF is read by the import: it has no \"read\"")
			continue
		case !pdf && it.Read == nil:
			bad(i, "a picture needs \"read\": what it shows")
			continue
		case !pdf && !strings.HasPrefix(it.Mime, "image/"):
			bad(i, "mime %q is neither a PDF nor a picture", it.Mime)
			continue
		}
		if it.Read != nil {
			rep, err := it.Read.report()
			if err != nil {
				bad(i, "read: %v", err)
				continue
			}
			c.Read = &rep
		}
		out = append(out, c)
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("manifest.json has problems, nothing was imported:\n  %s", strings.Join(problems, "\n  "))
	}
	return out, nil
}

// report is a reading as the results keep it.
func (r Reading) report() (Report, error) {
	day, err := time.Parse(time.DateOnly, r.TestDate)
	if err != nil {
		return Report{}, fmt.Errorf("test_date %q isn't a date like 2026-03-14", r.TestDate)
	}
	section := func(v int) bool { return v == 0 || (v >= 200 && v <= 800 && v%10 == 0) }
	switch {
	case !section(r.ReadingWriting) || !section(r.Math):
		return Report{}, fmt.Errorf("sections %d and %d aren't SAT scores", r.ReadingWriting, r.Math)
	case r.ReadingWriting == 0 && r.Math == 0:
		return Report{}, errors.New("no score")
	case r.ReadingWriting != 0 && r.Math != 0 && r.Total != r.ReadingWriting+r.Math:
		return Report{}, fmt.Errorf("total %d isn't %d + %d", r.Total, r.ReadingWriting, r.Math)
	}
	return Report{Name: strings.TrimSpace(r.Name), TestDate: day, Locator: strings.TrimSpace(r.Locator),
		Total: r.Total, ReadingWriting: r.ReadingWriting, Math: r.Math}, nil
}

// statusCounts is how many results have each status.
func (s *Service) statusCounts(ctx context.Context) (map[string]int, error) {
	rows, err := db.New(s.pool).StatusCounts(ctx, db.StatusCountsParams{AllOffices: true})
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, r := range rows {
		out[r.Status] = int(r.N)
	}
	return out, nil
}
