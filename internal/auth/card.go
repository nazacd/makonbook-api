package auth

import (
	"context"
	"errors"
	"net/http"

	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
)

// Error codes of the Telegram username parents see.
const (
	CodeInvalidTelegram = "invalid_telegram_username"
	CodeTelegramTaken   = "telegram_username_taken"
	CodeTelegramChanged = "telegram_username_changed"
	CodePhoneChanged    = "phone_changed"
)

// ParentCard is what the parents of a teacher's students see of them (spec
// 12.7), on the teacher's own profile. The phone and the photo are the
// school's to set; the Telegram username is the teacher's. Where the school's
// records give no phone, the teacher may show the one they sign in with.
type ParentCard struct {
	Phone *string `json:"phone"`
	// PhoneToShow is the number they sign in with, which parents would see if
	// they agreed (PUT /v1/me/parent-phone); null when phone is there already
	// or it isn't to be shown.
	PhoneToShow *string `json:"phone_to_show"`
	// PhoneShownByTeacher: phone is there because they agreed, and they can
	// take it back.
	PhoneShownByTeacher bool `json:"phone_shown_by_teacher"`

	TelegramUsername *string `json:"telegram_username"`
	PhotoURL         *string `json:"photo_url"`
	// TelegramToConfirm is a username the teacher saved and hasn't said is
	// theirs: parents don't see it.
	TelegramToConfirm *string `json:"telegram_to_confirm"`
}

// parentCard is null for whoever parents never see.
func (s *Service) parentCard(ctx context.Context, p people.Person) (*ParentCard, error) {
	if p.Kind != people.KindTeacher || p.Office {
		return nil, nil
	}
	cards, err := s.people.TeacherCards(ctx, []int32{p.ID})
	if err != nil {
		return nil, err
	}
	c, ok := cards[p.ID]
	if !ok {
		return nil, nil
	}
	out := ParentCard{PhoneShownByTeacher: c.ShownByThem}
	if c.ToShow != "" {
		out.PhoneToShow = &c.ToShow
	}
	if c.Phone != "" {
		out.Phone = &c.Phone
	}
	if c.Telegram != "" {
		out.TelegramUsername = &c.Telegram
	}
	if c.ToConfirm != "" {
		out.TelegramToConfirm = &c.ToConfirm
	}
	if c.PhotoID != "" {
		u := photoPath + c.PhotoID
		out.PhotoURL = &u
	}
	return &out, nil
}

// showPhone lets parents see the number the teacher signs in with, or (null)
// takes it back.
func (h *Handler) showPhone(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	var req struct {
		Phone *string `json:"phone"`
	}
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	phone := ""
	if req.Phone != nil {
		phone = *req.Phone
	}
	err := people.ErrNotFound
	if p.Kind == people.KindTeacher {
		err = h.svc.people.ShowPhone(r.Context(), p.ID, phone)
	}
	switch {
	case errors.Is(err, people.ErrPhoneChanged):
		httpx.WriteError(w, r, http.StatusConflict, CodePhoneChanged, "this isn't the number you sign in with, or it can't be shown: look at it again")
	case errors.Is(err, people.ErrNotFound):
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only for teachers with groups: parents see it")
	case err != nil:
		h.internal(w, r, "show phone", err)
	default:
		h.me(w, r)
	}
}

// setTelegramUsername saves the username parents write to; null or "" takes it
// away. It isn't the Telegram sign-in. Parents see it once it is confirmed: a
// slip of the finger is somebody else's page.
func (h *Handler) setTelegramUsername(w http.ResponseWriter, r *http.Request) {
	h.telegram(w, r, h.svc.people.SetTelegramUsername)
}

// confirmTelegramUsername: the teacher has opened the page of the username that
// is saved, and it is theirs.
func (h *Handler) confirmTelegramUsername(w http.ResponseWriter, r *http.Request) {
	h.telegram(w, r, h.svc.people.ConfirmTelegramUsername)
}

func (h *Handler) telegram(w http.ResponseWriter, r *http.Request, do func(ctx context.Context, teacher int32, name string) error) {
	p, _ := PrincipalFrom(r.Context())
	var req struct {
		Username *string `json:"username"`
	}
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if p.Kind != people.KindTeacher {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only for teachers: parents see it")
		return
	}
	name := ""
	if req.Username != nil {
		var ok bool
		if name, ok = people.ParseTelegramUsername(*req.Username); !ok {
			httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalidTelegram,
				"a Telegram username is like @kamola_math: English letters, digits and _, at least 4 characters")
			return
		}
	}
	switch err := do(r.Context(), p.ID, name); {
	case errors.Is(err, people.ErrTelegramTaken):
		httpx.WriteError(w, r, http.StatusConflict, CodeTelegramTaken, "another teacher already has this username. Please check yours, or ask the office")
	case errors.Is(err, people.ErrTelegramChanged):
		httpx.WriteError(w, r, http.StatusConflict, CodeTelegramChanged, "another username is saved now: look at it again")
	case errors.Is(err, people.ErrNotFound):
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only for teachers with groups: parents see it")
	case err != nil:
		h.internal(w, r, "telegram username", err)
	default:
		h.me(w, r)
	}
}
