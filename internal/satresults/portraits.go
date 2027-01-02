package satresults

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"image"
	_ "image/jpeg" // DecodeConfig
	_ "image/png"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	_ "golang.org/x/image/webp" // DecodeConfig

	db "github.com/nazacd/makonbook-api/internal/satresults/satresultsdb"
)

// Teachers' portraits (spec 37.10): the school's own picture of each
// teacher, the same studio look for everyone, chosen by the office (a super
// admin) and shown on the results board before the teacher's own account
// photo. Kept in photos, so the app serves it at /v1/photos/{id} with no
// token, like a profile photo; a new portrait gets a new id (old URLs are
// cached as immutable) and the old one is deleted.

// MaxPortraitBytes is the largest picture kept as a portrait or a photo.
const MaxPortraitBytes = 512 << 10

var (
	ErrPortraitTooLarge = errors.New("the portrait must be at most 512 KB")
	ErrInvalidPortrait  = errors.New("the portrait must be a JPEG, PNG or WebP image of at most 4096 pixels a side")
)

// Portrait is a teacher the office gives a portrait to.
type Portrait struct {
	ID       int32  `json:"id"`
	Name     string `json:"name"`
	Employed bool   `json:"employed"`
	// Credited: has counted results (the statistics show them).
	Credited bool `json:"credited"`
	// Support: a support teacher (spec 36), whose portrait their students
	// and the parents see like a teacher's.
	Support bool `json:"support"`
	// PortraitURL is the office's portrait, PhotoURL the teacher's own
	// account photo (both on the admin panel's origin).
	PortraitURL *string `json:"portrait_url"`
	PhotoURL    *string `json:"photo_url"`
}

// Portraits lists the teachers working now and those with counted results.
func (s *Service) Portraits(ctx context.Context) ([]Portrait, error) {
	rows, err := db.New(s.pool).PortraitTeachers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Portrait, 0, len(rows))
	for _, r := range rows {
		out = append(out, Portrait{
			ID:          r.ID,
			Name:        strings.Join(strings.Fields(r.Name), " "),
			Employed:    !r.Fired,
			Credited:    r.Credited,
			Support:     r.Support,
			PortraitURL: photoURL(r.PortraitID),
			PhotoURL:    photoURL(r.PhotoID),
		})
	}
	return out, nil
}

// SetPortrait stores data as the teacher's portrait (a teacher merged into
// another gives it to that one) and returns whose it became.
func (s *Service) SetPortrait(ctx context.Context, teacher int32, data []byte) (int32, error) {
	typ, err := portraitType(data)
	if err != nil {
		return 0, err
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return 0, err
	}
	id := base64.RawURLEncoding.EncodeToString(b)
	return s.replacePortrait(ctx, teacher, func(q *db.Queries, owner int32) error {
		if err := q.InsertPhoto(ctx, db.InsertPhotoParams{ID: id, ContentType: typ, Data: data}); err != nil {
			return err
		}
		return q.AddPortrait(ctx, db.AddPortraitParams{TeacherID: owner, PhotoID: id})
	})
}

// RemovePortrait takes the teacher's portrait away.
func (s *Service) RemovePortrait(ctx context.Context, teacher int32) error {
	_, err := s.replacePortrait(ctx, teacher, func(*db.Queries, int32) error { return nil })
	return err
}

// replacePortrait drops the portrait of the teacher it belongs to (its photo
// with it) and calls next for the new one. A teacher is one MakonBook keeps,
// or one credited with results (who may have left before it kept teachers).
func (s *Service) replacePortrait(ctx context.Context, teacher int32, next func(q *db.Queries, owner int32) error) (int32, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := db.New(tx)
	owner, err := q.PortraitOwner(ctx, teacher)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	if err := q.DropPortrait(ctx, owner); err != nil {
		return 0, err
	}
	if err := next(q, owner); err != nil {
		return 0, err
	}
	return owner, tx.Commit(ctx)
}

// CheckPortrait checks the bytes are a picture kept as a portrait or a
// photo (a JPEG, PNG or WebP of at most 512 KB and 4096 pixels a side) and
// returns its type.
func CheckPortrait(data []byte) (string, error) { return portraitType(data) }

// portraitType checks the bytes are an image we keep, by what they are, not
// what they say.
func portraitType(data []byte) (string, error) {
	if len(data) > MaxPortraitBytes {
		return "", ErrPortraitTooLarge
	}
	typ := http.DetectContentType(data)
	if typ != "image/jpeg" && typ != "image/png" && typ != "image/webp" {
		return "", ErrInvalidPortrait
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 4096 || cfg.Height > 4096 || "image/"+format != typ {
		return "", ErrInvalidPortrait
	}
	return typ, nil
}
