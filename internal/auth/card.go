package auth

import (
	"context"
	"errors"
	"net/http"

	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
)

// CodeInvalidTelegram: what was typed can't be a Telegram username.
const CodeInvalidTelegram = "invalid_telegram_username"

// ParentCard is what the parents of a teacher's students see of them (spec
// 12.7), on the teacher's own profile. The phone and the photo are the
// school's to set; the Telegram username is the teacher's.
type ParentCard struct {
	Phone            *string `json:"phone"`
	TelegramUsername *string `json:"telegram_username"`
	PhotoURL         *string `json:"photo_url"`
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
	var out ParentCard
	if c.Phone != "" {
		out.Phone = &c.Phone
	}
	if c.Telegram != "" {
		out.TelegramUsername = &c.Telegram
	}
	if c.PhotoID != "" {
		u := photoPath + c.PhotoID
		out.PhotoURL = &u
	}
	return &out, nil
}

// setTelegramUsername sets the username parents write to; null or "" takes it
// away. It isn't the Telegram sign-in.
func (h *Handler) setTelegramUsername(w http.ResponseWriter, r *http.Request) {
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
	err := h.svc.people.SetTelegramUsername(r.Context(), p.ID, name)
	if errors.Is(err, people.ErrNotFound) {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only for teachers with groups: parents see it")
		return
	}
	if err != nil {
		h.internal(w, r, "set telegram username", err)
		return
	}
	h.me(w, r)
}
