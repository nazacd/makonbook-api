package ownhomework

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/ledongthuc/pdf"

	"github.com/nazacd/makonbook-api/internal/ownhomework/ownhomeworkdb"
	"github.com/nazacd/makonbook-api/internal/permissions"
)

// Uploads come in small parts, for a phone on a weak connection: every call
// can be sent again, and the key the app made (one per file it picks) makes
// one set at most.

// PartSize is a part's bytes (the last one has the rest). The server's proxy
// takes bodies up to 1 MB.
const PartSize = 512 << 10

// uploadKept is how long an upload that wasn't finished waits.
const uploadKept = 24 * time.Hour

// unfinishedKept is how many unfinished uploads a teacher has at most: a new
// one takes the place of the oldest.
const unfinishedKept = 5

// UploadInput is what comes with a file.
type UploadInput struct {
	Key     string `json:"key"`
	Size    int    `json:"size"`
	Name    string `json:"name"`
	Subject string `json:"subject"`
	Title   string `json:"title"`
}

// Upload is how far an upload is.
type Upload struct {
	Key      string  `json:"key"`
	PartSize int     `json:"part_size"`
	Parts    int     `json:"parts"`
	Have     []int16 `json:"have"`
	Set      *Set    `json:"set"` // once it is finished
}

func parts(size int) int { return (size + PartSize - 1) / PartSize }

// StartUpload begins an upload, or says how far the one with this key is.
func (s *Service) StartUpload(ctx context.Context, teacher int32, in UploadInput) (Upload, error) {
	key, ok := parseUUID(in.Key)
	if !ok {
		return Upload{}, &InputError{"key: a UUID the app makes for the file"}
	}
	q := s.q()
	up, err := q.GetUpload(ctx, ownhomeworkdb.GetUploadParams{TeacherID: teacher, Key: key})
	if err == nil {
		return s.upload(ctx, teacher, up)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Upload{}, err
	}
	l, err := s.limits(ctx, s.pool, teacher)
	if err != nil {
		return Upload{}, err
	}
	if err := l.refusal(); err != nil {
		return Upload{}, err
	}
	name := cleanName(in.Name)
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = strings.TrimSpace(strings.TrimSuffix(name, path.Ext(name)))
	}
	if title == "" {
		title = "Homework"
	}
	switch {
	case in.Subject != "math" && in.Subject != "english":
		return Upload{}, &InputError{"Choose the subject: math or English."}
	case in.Size <= 0:
		return Upload{}, &InputError{"The file is empty."}
	case in.Size > l.MaxBytes:
		return Upload{}, &InputError{fmt.Sprintf("The PDF is larger than %d MB. Upload only the pages you need, or a smaller scan.", l.MaxBytes>>20)}
	case len([]rune(title)) > maxTitle:
		return Upload{}, &InputError{fmt.Sprintf("The title is at most %d characters.", maxTitle)}
	}
	if err := q.StartUpload(ctx, ownhomeworkdb.StartUploadParams{TeacherID: teacher, Key: key, Size: int32(in.Size), Name: name, //nolint:gosec // at most 40 MB
		Subject: in.Subject, Title: title}); err != nil {
		return Upload{}, err
	}
	if err := q.DropSpareUploads(ctx, ownhomeworkdb.DropSpareUploadsParams{TeacherID: teacher, Keep: unfinishedKept}); err != nil {
		return Upload{}, err
	}
	if up, err = q.GetUpload(ctx, ownhomeworkdb.GetUploadParams{TeacherID: teacher, Key: key}); err != nil {
		return Upload{}, err
	}
	return s.upload(ctx, teacher, up)
}

func (s *Service) upload(ctx context.Context, teacher int32, up ownhomeworkdb.HomeworkUpload) (Upload, error) {
	out := Upload{Key: uuidText(up.Key), PartSize: PartSize, Parts: parts(int(up.Size)), Have: []int16{}}
	if up.SetID.Valid {
		set, err := s.Set(ctx, teacher, uuidText(up.SetID))
		if err != nil {
			return out, err
		}
		out.Set = &set
		for n := range out.Parts {
			out.Have = append(out.Have, int16(n)) //nolint:gosec // at most 80
		}
		return out, nil
	}
	have, err := s.q().UploadParts(ctx, up.ID)
	if have != nil {
		out.Have = have
	}
	return out, err
}

// PutPart keeps one part of an upload.
func (s *Service) PutPart(ctx context.Context, teacher int32, key string, n int, body []byte) (Upload, error) {
	k, ok := parseUUID(key)
	if !ok {
		return Upload{}, ErrNotFound
	}
	q := s.q()
	up, err := q.GetUpload(ctx, ownhomeworkdb.GetUploadParams{TeacherID: teacher, Key: k})
	if errors.Is(err, pgx.ErrNoRows) {
		return Upload{}, ErrNotFound
	}
	if err != nil {
		return Upload{}, err
	}
	if up.SetID.Valid {
		return s.upload(ctx, teacher, up) // finished: nothing to add
	}
	if no, err := refusedAI(ctx, s.pool, teacher); err != nil {
		return Upload{}, err
	} else if no {
		return Upload{}, permissions.ErrAIRefused
	}
	total := parts(int(up.Size))
	if n < 0 || n >= total {
		return Upload{}, &InputError{fmt.Sprintf("the parts are 0 to %d", total-1)}
	}
	want := PartSize
	if n == total-1 {
		want = int(up.Size) - (total-1)*PartSize
	}
	if len(body) != want {
		return Upload{}, &InputError{fmt.Sprintf("part %d has %d bytes, not %d", n, want, len(body))}
	}
	if err := q.PutPart(ctx, ownhomeworkdb.PutPartParams{UploadID: up.ID, N: int16(n), Body: body}); err != nil { //nolint:gosec // checked
		return Upload{}, err
	}
	return s.upload(ctx, teacher, up)
}

// FinishUpload makes the set of a whole upload and queues its reading. A
// file this teacher imported before is refused with that set (same_file),
// unless again. made is false when the key had made its set already.
func (s *Service) FinishUpload(ctx context.Context, teacher int32, key string, again bool) (set Set, made bool, err error) {
	k, ok := parseUUID(key)
	if !ok {
		return Set{}, false, ErrNotFound
	}
	var id pgtype.UUID
	var file string
	var same ownhomeworkdb.HomeworkSet
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := ownhomeworkdb.New(tx)
		up, err := q.LockUpload(ctx, ownhomeworkdb.LockUploadParams{TeacherID: teacher, Key: k})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if up.SetID.Valid {
			id = up.SetID
			return nil
		}
		body, err := wholeFile(ctx, q, up)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		if !again {
			old, err := q.SetOfFile(ctx, ownhomeworkdb.SetOfFileParams{TeacherID: teacher, FileSha: sum[:]})
			if err == nil {
				same = old
				return errSameFile
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		l, err := s.limits(ctx, tx, teacher)
		if err != nil {
			return err
		}
		if err := l.refusal(); err != nil {
			return err
		}
		pages, err := countPages(body)
		if err != nil {
			return err
		}
		if pages > l.MaxPages {
			return tooManyPages(pages, l.MaxPages)
		}
		if err := l.room(pages); err != nil {
			return err
		}
		id = pgtype.UUID{Bytes: uuid.New(), Valid: true}
		file = fileKey(id, "original.pdf")
		if err := s.store.Put(ctx, file, body, "application/pdf"); err != nil {
			return err
		}
		// Counted and let in one at a time, so two uploads at once don't
		// both take the last import.
		if err := q.LockLimits(ctx, lockLimits); err != nil {
			return err
		}
		if l, err = s.limits(ctx, tx, teacher); err != nil {
			return err
		}
		if err := l.room(pages); err != nil {
			return err
		}
		if _, err := q.InsertSet(ctx, ownhomeworkdb.InsertSetParams{ID: id, TeacherID: teacher, Title: up.Title, Subject: up.Subject, File: text(file), FileName: up.Name,
			FileSha: sum[:], Pages: pgtype.Int4{Int32: int32(pages), Valid: pages > 0}}); err != nil { //nolint:gosec // small
			return err
		}
		if _, err := q.InsertImport(ctx, ownhomeworkdb.InsertImportParams{SetID: id, TeacherID: teacher, Pages: int32(pages)}); err != nil { //nolint:gosec // small
			return err
		}
		if err := q.UploadDone(ctx, ownhomeworkdb.UploadDoneParams{ID: up.ID, SetID: id}); err != nil {
			return err
		}
		made = true
		return q.DropParts(ctx, up.ID)
	})
	if errors.Is(err, errSameFile) {
		view, err := s.Set(ctx, teacher, uuidText(same.ID))
		if err != nil {
			return Set{}, false, err
		}
		return Set{}, false, &StateError{Status: 409, Code: CodeSameFile, Message: "You imported this file before: " + same.Title + ".", More: map[string]any{"set": view}}
	}
	if err != nil {
		if file != "" {
			_ = s.store.Delete(context.WithoutCancel(ctx), file)
		}
		return Set{}, false, err
	}
	set, err = s.Set(ctx, teacher, uuidText(id))
	return set, made, err
}

var errSameFile = errors.New("imported before")

// lockLimits is the advisory lock the imports are counted under.
const lockLimits = 4400

func tooManyPages(pages, limit int) error {
	return &InputError{fmt.Sprintf("The PDF has %d pages: %d is the most. Upload only the pages with the homework.", pages, limit)}
}

func wholeFile(ctx context.Context, q *ownhomeworkdb.Queries, up ownhomeworkdb.HomeworkUpload) ([]byte, error) {
	have, err := q.UploadParts(ctx, up.ID)
	if err != nil {
		return nil, err
	}
	var missing []int16
	for n := range int16(parts(int(up.Size))) { //nolint:gosec // at most 80
		if !slices.Contains(have, n) {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		return nil, &StateError{Status: 409, Code: CodePartsMissing, Message: "Some of the file isn't here yet.", More: map[string]any{"missing": missing}}
	}
	bodies, err := q.PartBodies(ctx, up.ID)
	if err != nil {
		return nil, err
	}
	body := bytes.Join(bodies, nil)
	if !bytes.HasPrefix(body, []byte("%PDF-")) {
		return nil, &InputError{"This isn't a PDF. Save the file as a PDF first."}
	}
	return body, nil
}

// countPages is a PDF's pages, or 0 when this quick look can't tell (the
// worker counts then). A password is told at once.
func countPages(body []byte) (n int, err error) {
	defer func() {
		if recover() != nil { // the library panics on some damaged files
			n, err = 0, nil
		}
	}()
	r, err := pdf.NewReader(bytes.NewReader(body), int64(len(body)))
	if errors.Is(err, pdf.ErrInvalidPassword) {
		return 0, &InputError{"This PDF is behind a password. Save a copy without one."}
	}
	if err != nil {
		return 0, nil //nolint:nilerr // the worker reads it with a better tool
	}
	return max(0, r.NumPage()), nil
}

// CleanUploads clears what was never finished.
func (s *Service) CleanUploads(ctx context.Context) (int64, error) {
	now := s.now()
	return s.q().DropOldUploads(ctx, ownhomeworkdb.DropOldUploadsParams{Unfinished: stamp(now.Add(-uploadKept)), Finished: stamp(now.AddDate(0, 0, -30))})
}

func cleanName(s string) string {
	s = path.Base(strings.ReplaceAll(strings.TrimSpace(s), "\\", "/"))
	if s == "." || s == "/" {
		return ""
	}
	return clip(strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, s), 120)
}

func fileKey(id pgtype.UUID, name string) string { return setPrefix + uuidText(id) + "/" + name }
