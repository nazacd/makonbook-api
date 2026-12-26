package parents

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/httpx"
)

// Networks remembers from where the platform is used, for the office's switch
// (spec 12.2): the school's own network, where teachers and the office are, and
// those of parents who signed in before. Each is written once a day at most;
// nobody waits or is refused for it.
type Networks struct {
	svc        *Service
	trustProxy bool
	log        *slog.Logger

	mu    sync.Mutex
	day   int64           // the day noted is of
	noted map[string]bool // trusted networks written today
}

func NewNetworks(svc *Service, trustProxy bool, log *slog.Logger) *Networks {
	return &Networks{svc: svc, trustProxy: trustProxy, log: log, noted: map[string]bool{}}
}

// Saw notes the network of a request by somebody who is surely no guesser.
func (n *Networks) Saw(r *http.Request) {
	network := sources(httpx.ClientIP(r, n.trustProxy))[0].key
	day := n.svc.now().Unix() / 86400
	n.mu.Lock()
	if n.day != day {
		n.day, n.noted = day, map[string]bool{}
	}
	known := n.noted[network]
	n.noted[network] = true
	n.mu.Unlock()
	if !known {
		n.saw(r.Context(), network, true)
	}
}

func (n *Networks) saw(ctx context.Context, network string, trusted bool) {
	if n.svc.pool == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := n.svc.SawNetwork(ctx, network, trusted); err != nil {
		n.log.ErrorContext(ctx, "parents: remember a network", "err", err)
	}
}
