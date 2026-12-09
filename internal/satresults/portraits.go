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
	"github.com/jackc/pgx/v5/pgtype"
	_ "golang.org/x/image/webp" // DecodeConfig

	db "github.com/nazacd/makonbook-api/internal/satresults/satresultsdb"
)

// Teachers' portraits (spec 37.10): the school's own picture of each
// teacher, the same studio look for everyone, chosen by the office (a super
// admin) and shown on the results board before the teacher's own account
// photo. Kept in photos, so the app serves it at /v1/photos/{id} with no
// token, like a profile photo; a new portrait gets a new id (old URLs are
// cached as immutable) and the old one is deleted.

const maxPortraitBytes = 512 << 10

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
			Name:        strings.TrimSpace(strings.TrimSpace(r.FirstName) + " " + strings.TrimSpace(r.LastName)),
			Employed:    !r.Fired,
			Credited:    r.Credited,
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
	return s.replacePortrait(ctx, teacher, func(q *db.Queries) (pgtype.Text, error) {
		if err := q.InsertPhoto(ctx, db.InsertPhotoParams{ID: id, ContentType: typ, Data: data}); err != nil {
			return pgtype.Text{}, err
		}
		return pgtype.Text{String: id, Valid: true}, nil
	})
}

// RemovePortrait takes the teacher's portrait away.
func (s *Service) RemovePortrait(ctx context.Context, teacher int32) error {
	_, err := s.replacePortrait(ctx, teacher, func(*db.Queries) (pgtype.Text, error) { return pgtype.Text{}, nil })
	return err
}

func (s *Service) replacePortrait(ctx context.Context, teacher int32, next func(*db.Queries) (pgtype.Text, error)) (int32, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := db.New(tx)
	cur, err := q.PortraitOf(ctx, teacher)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	id, err := next(q)
	if err != nil {
		return 0, err
	}
	if err := q.SetPortrait(ctx, db.SetPortraitParams{PortraitID: id, ID: cur.ID}); err != nil {
		return 0, err
	}
	if cur.PortraitID.Valid {
		if err := q.DeletePhoto(ctx, cur.PortraitID.String); err != nil {
			return 0, err
		}
	}
	return cur.ID, tx.Commit(ctx)
}

// portraitType checks the bytes are an image we keep, by what they are, not
// what they say.
func portraitType(data []byte) (string, error) {
	if len(data) > maxPortraitBytes {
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
