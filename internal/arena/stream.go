package arena

import (
	"context"
	"net/http"
	"time"

	"github.com/nazacd/makonbook-api/internal/arena/arenadb"
)

// Hello is the first event of a stream.
type Hello struct {
	ServerTime time.Time `json:"server_time"`
	PlayerID   int64     `json:"player_id"`
	Playing    *string   `json:"playing"`
}

// stream is GET /v1/arena/stream: server-sent events for the signed-in
// player (the queue, their matches; later invitations and messages) and, with
// ?watch=<match>, a match they spectate. A comment every 15 seconds keeps
// proxies from closing it; nginx is told not to buffer it.
func (h *Handler) stream(w http.ResponseWriter, r *http.Request, p arenadb.ArenaPlayer) {
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{}) // the server's write timeout would cut it
	hd := w.Header()
	hd.Set("Content-Type", "text/event-stream")
	hd.Set("Cache-Control", "no-cache, no-transform")
	hd.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	watch := r.URL.Query().Get("watch")
	if watch != "" {
		if _, ok := parseUUID(watch); !ok {
			watch = ""
		}
	}
	c := h.e.connect(p.ID, watch)
	defer h.e.disconnect(c)

	hello := Hello{ServerTime: h.e.now(), PlayerID: p.ID}
	if m := h.e.matchOf(p.ID); m != "" {
		hello.Playing = &m
	}
	write := func(b []byte) bool {
		if _, err := w.Write(b); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !write(event("hello", hello)) {
		return
	}
	// The state now, so a stream opened mid-match draws it at once.
	if m := h.e.get(firstNonEmpty(watch, h.e.matchOf(p.ID))); m != nil {
		m.mu.Lock()
		v := m.view(m.seatOf(p.ID))
		m.mu.Unlock()
		if !write(event("match", v)) {
			return
		}
	}
	if st := h.e.queueStatus(p.ID); st.Searching {
		if !write(event("queue", st)) {
			return
		}
	}
	beat := time.NewTicker(heartbeat)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-h.e.done:
			return
		case <-c.closed:
			return
		case <-beat.C:
			if !write([]byte(": ping\n\n")) {
				return
			}
		case b := <-c.ch:
			if !write(b) {
				return
			}
		}
	}
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// friendIDs are a player's friends (spec 32.6); none until friends exist.
func (e *Engine) friendIDs(_ context.Context, _ int64) ([]int64, error) {
	return []int64{}, nil
}
