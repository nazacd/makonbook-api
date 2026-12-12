package push

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// Message is one notification for one phone, as Expo's push service takes it
// (docs.expo.dev/push-notifications/sending-notifications).
type Message struct {
	To         string         `json:"to"`
	Title      string         `json:"title"`
	Body       string         `json:"body"`
	Data       map[string]any `json:"data,omitempty"`
	Sound      string         `json:"sound,omitempty"`      // iOS: "default"
	Priority   string         `json:"priority,omitempty"`   // "high": shown at once
	TTL        int            `json:"ttl,omitempty"`        // seconds it may wait for a phone that is off
	Badge      *int           `json:"badge,omitempty"`      // iOS: the app icon's number
	ChannelID  string         `json:"channelId,omitempty"`  // Android: must exist on the phone, or nothing shows
	CollapseID string         `json:"collapseId,omitempty"` // a later one replaces an earlier one (in transit; shown too on iOS)
	Tag        string         `json:"tag,omitempty"`        // Android: replaces the one already shown
	ThreadID   string         `json:"threadId,omitempty"`   // grouped together
}

// Ticket is Expo's answer for one message: taken (ID, for the receipt), or
// refused. Gone: the token no longer belongs to a phone.
type Ticket struct {
	ID   string
	Err  string
	Gone bool
}

// Receipt is what became of a taken message at Apple's or Google's service.
type Receipt struct {
	Err  string
	Gone bool
	// Credentials: Apple or Google refused the school's own credentials: no
	// push reaches anyone until an admin fixes them.
	Credentials bool
}

// Sender hands messages to a push service.
type Sender interface {
	// Send answers with one ticket per message, in order. An error means the
	// whole request failed and may be tried again.
	Send(ctx context.Context, msgs []Message) ([]Ticket, error)
	// Receipts answers for the tickets it has a receipt for; the others are
	// left out.
	Receipts(ctx context.Context, ids []string) (map[string]Receipt, error)
}

// MaxBatch and MaxReceipts are Expo's limits for one request.
const (
	MaxBatch    = 100
	MaxReceipts = 1000
)

// Log is the development sender: it writes each message to the log instead
// of sending it.
type Log struct{ Logger *slog.Logger }

func (l Log) Send(_ context.Context, msgs []Message) ([]Ticket, error) {
	out := make([]Ticket, len(msgs))
	for _, m := range msgs {
		l.Logger.Warn("push not sent (PUSH_PROVIDER=log)", slog.String("to", m.To), slog.String("title", m.Title),
			slog.String("body", m.Body), slog.String("channel", m.ChannelID), slog.Any("data", m.Data))
	}
	return out, nil
}

func (Log) Receipts(context.Context, []string) (map[string]Receipt, error) { return nil, nil }

// ExpoURL is Expo's push service.
const ExpoURL = "https://exp.host"

// Expo sends through Expo's push service: POST /--/api/v2/push/send with up
// to 100 messages answers with a ticket each; POST /--/api/v2/push/getReceipts
// with up to 1000 ticket ids answers with what Apple or Google said. With
// "enhanced security" switched on for the Expo project, AccessToken is
// required (Authorization: Bearer).
type Expo struct {
	AccessToken string
	BaseURL     string       // ExpoURL when empty; tests use their own
	Client      *http.Client // a client with a 20 s timeout when nil
}

type expoError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type expoResult struct {
	Status  string `json:"status"`
	ID      string `json:"id"`
	Message string `json:"message"`
	Details struct {
		Error string `json:"error"`
	} `json:"details"`
}

func (e *Expo) Send(ctx context.Context, msgs []Message) ([]Ticket, error) {
	if len(msgs) == 0 {
		return nil, nil
	}
	if len(msgs) > MaxBatch {
		return nil, fmt.Errorf("expo push: %d messages in one request, %d at most", len(msgs), MaxBatch)
	}
	var out struct {
		Data   []expoResult `json:"data"`
		Errors []expoError  `json:"errors"`
	}
	if err := e.post(ctx, "/--/api/v2/push/send", msgs, &out); err != nil {
		return nil, err
	}
	if len(out.Errors) > 0 {
		return nil, fmt.Errorf("expo push: %s: %s", out.Errors[0].Code, out.Errors[0].Message)
	}
	if len(out.Data) != len(msgs) {
		return nil, fmt.Errorf("expo push: %d tickets for %d messages", len(out.Data), len(msgs))
	}
	tickets := make([]Ticket, len(msgs))
	for i, d := range out.Data {
		if d.Status == "ok" {
			tickets[i] = Ticket{ID: d.ID}
			continue
		}
		tickets[i] = Ticket{Err: reason(d), Gone: d.Details.Error == "DeviceNotRegistered"}
	}
	return tickets, nil
}

func (e *Expo) Receipts(ctx context.Context, ids []string) (map[string]Receipt, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > MaxReceipts {
		return nil, fmt.Errorf("expo push: %d receipts in one request, %d at most", len(ids), MaxReceipts)
	}
	var out struct {
		Data   map[string]expoResult `json:"data"`
		Errors []expoError           `json:"errors"`
	}
	if err := e.post(ctx, "/--/api/v2/push/getReceipts", map[string]any{"ids": ids}, &out); err != nil {
		return nil, err
	}
	if len(out.Errors) > 0 {
		return nil, fmt.Errorf("expo push: %s: %s", out.Errors[0].Code, out.Errors[0].Message)
	}
	receipts := make(map[string]Receipt, len(out.Data))
	for id, d := range out.Data {
		if d.Status == "ok" {
			receipts[id] = Receipt{}
			continue
		}
		receipts[id] = Receipt{Err: reason(d), Gone: d.Details.Error == "DeviceNotRegistered",
			Credentials: d.Details.Error == "InvalidCredentials" || d.Details.Error == "MismatchSenderId"}
	}
	return receipts, nil
}

func reason(d expoResult) string {
	switch {
	case d.Details.Error != "" && d.Message != "":
		return d.Details.Error + ": " + d.Message
	case d.Details.Error != "":
		return d.Details.Error
	case d.Message != "":
		return d.Message
	}
	return "refused"
}

func (e *Expo) post(ctx context.Context, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	base := e.BaseURL
	if base == "" {
		base = ExpoURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if e.AccessToken != "" {
		req.Header.Set("Authorization", "Bearer "+e.AccessToken)
	}
	client := e.Client
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("expo push: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("expo push: %w", err)
	}
	// A refused request still carries {"errors": […]}: read it for the reason.
	if jsonErr := json.Unmarshal(raw, out); jsonErr != nil {
		return fmt.Errorf("expo push: status %d, unreadable answer", res.StatusCode)
	}
	if res.StatusCode >= 400 {
		var refused struct {
			Errors []expoError `json:"errors"`
		}
		if json.Unmarshal(raw, &refused) == nil && len(refused.Errors) > 0 {
			return fmt.Errorf("expo push: status %d: %s: %s", res.StatusCode, refused.Errors[0].Code, refused.Errors[0].Message)
		}
		return fmt.Errorf("expo push: status %d", res.StatusCode)
	}
	return nil
}
