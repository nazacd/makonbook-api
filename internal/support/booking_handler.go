package support

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
)

// Teachers' bookings over HTTP (spec 36.7).

func (h *Handler) registerBookings(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/teacher/support-bookings", h.require(h.booker(h.bookings)))
	mux.HandleFunc("GET /v1/teacher/support-bookings/options", h.require(h.booker(h.bookOptions)))
	mux.HandleFunc("POST /v1/teacher/support-bookings", h.require(h.booker(h.book)))
	mux.HandleFunc("GET /v1/teacher/support-bookings/{id}", h.require(h.booker(h.oneBooking)))
	mux.HandleFunc("PUT /v1/teacher/support-bookings/{id}", h.require(h.booker(h.changeBooking)))
	mux.HandleFunc("POST /v1/teacher/support-bookings/{id}/cancel", h.require(h.booker(h.cancelBooking)))
	mux.HandleFunc("GET /v1/teacher/support/sessions/{id}/slots", h.require(h.teacher(h.sessionSlots)))
	mux.HandleFunc("POST /v1/teacher/support/sessions/{id}/move", h.require(h.teacher(h.moveSession)))
}

// booker lets in every teacher.
func (h *Handler) booker(next func(http.ResponseWriter, *http.Request, int32)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.PrincipalFrom(r.Context())
		if p.Kind != people.KindTeacher {
			httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "not a teacher")
			return
		}
		next(w, r, p.ID)
	}
}

// failSlot answers a time that can't be had with the nearest free ones.
func failSlot(w http.ResponseWriter, r *http.Request, e *SlotError) {
	code := CodeSlotTaken
	if len(e.Clashes) > 0 {
		code = CodeBusy
	}
	nearest := e.Nearest
	if nearest == nil {
		nearest = []Slot{}
	}
	httpx.WriteJSON(w, r, http.StatusConflict, map[string]any{"error": map[string]any{
		"code": code, "message": e.Message, "clashes": e.Clashes, "nearest": nearest, "request_id": httpx.RequestID(r.Context())}})
}

func failFull(w http.ResponseWriter, r *http.Request, e *FullError) {
	httpx.WriteJSON(w, r, http.StatusConflict, map[string]any{"error": map[string]any{
		"code": CodeFull, "message": e.Error(), "places": e.Places, "request_id": httpx.RequestID(r.Context())}})
}

func (h *Handler) bookings(w http.ResponseWriter, r *http.Request, teacher int32) {
	number := func(name string) int {
		v := r.URL.Query().Get(name)
		if v == "" {
			return 0
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			return -1 // refused
		}
		return n
	}
	out, err := h.svc.Bookings(r.Context(), teacher, number("offset"), number("limit"))
	if err != nil {
		h.fail(w, r, "support bookings", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) bookOptions(w http.ResponseWriter, r *http.Request, teacher int32) {
	bad := func(what string) { httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalid, what) }
	v := r.URL.Query()
	in := OptionsInput{BookingID: v.Get("booking_id"), OwnWords: v.Get("own_words") == "true"}
	if g := v.Get("group_id"); g != "" {
		id, err := strconv.ParseInt(g, 10, 32)
		if err != nil {
			bad("group_id is a group's id")
			return
		}
		in.GroupID = int32(id)
	}
	if t := v.Get("topic_id"); t != "" {
		id, err := strconv.ParseInt(t, 10, 64)
		if err != nil {
			bad("topic_id is a topic's id")
			return
		}
		in.TopicID = id
	}
	for _, part := range strings.Split(v.Get("students"), ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		id, err := strconv.ParseInt(part, 10, 32)
		if err != nil {
			bad("students are ids with commas between them")
			return
		}
		in.Students = append(in.Students, int32(id))
	}
	out, err := h.svc.BookOptions(r.Context(), teacher, in)
	if err != nil {
		h.fail(w, r, "support booking options", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) book(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in BookInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, again, err := h.svc.Book(r.Context(), teacher, in)
	if err != nil {
		h.fail(w, r, "book a support session", err)
		return
	}
	status := http.StatusCreated
	if again {
		status = http.StatusOK
	}
	httpx.WriteJSON(w, r, status, out)
}

func (h *Handler) bookingOut(w http.ResponseWriter, r *http.Request, what string, out Booking, err error) {
	if err != nil {
		h.fail(w, r, what, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) oneBooking(w http.ResponseWriter, r *http.Request, teacher int32) {
	out, err := h.svc.Booking(r.Context(), teacher, r.PathValue("id"))
	h.bookingOut(w, r, "support booking", out, err)
}

func (h *Handler) changeBooking(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in ChangeInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.ChangeBooking(r.Context(), teacher, r.PathValue("id"), in)
	h.bookingOut(w, r, "change a support booking", out, err)
}

func (h *Handler) cancelBooking(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in reasonInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.CancelBooking(r.Context(), teacher, r.PathValue("id"), in.Reason)
	h.bookingOut(w, r, "cancel a support booking", out, err)
}

func (h *Handler) sessionSlots(w http.ResponseWriter, r *http.Request, teacher int32) {
	out, err := h.svc.SessionSlots(r.Context(), teacher, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, "times to move a support session", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) moveSession(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in struct {
		StartsAt time.Time `json:"starts_at"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.MoveSession(r.Context(), teacher, r.PathValue("id"), in.StartsAt)
	h.planned(w, r, "move a support session", out, err)
}
