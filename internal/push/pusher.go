package push

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/push/pushdb"
)

const (
	claimBatch      = 500              // notifications taken in one pass
	sendLease       = 2 * time.Minute  // a claimed delivery is tried again after this if the pusher dies
	maxSendsPerPass = 20               // batches of MaxBatch sent in one pass
	defaultLife     = 24 * time.Hour   // a notification nobody gave an end is not pushed after this
	receiptAfter    = 15 * time.Minute // Expo has the receipt by then
	receiptGiveUp   = 24 * time.Hour   // Expo keeps receipts this long
	receiptsEvery   = 5 * time.Minute
	pruneEvery      = time.Hour
	keepDeliveries  = 14 * 24 * time.Hour
	keepPushOnly    = 2 * 24 * time.Hour
	alertEvery      = time.Hour
)

// Delivery statuses (migration 00073).
const (
	StatusSent      = "sent"
	StatusDelivered = "delivered"
	StatusFailed    = "failed"
	StatusExpired   = "expired"
)

// QuietHours is the part of the night in which nothing is pushed (the
// school's time zone): what can wait comes when they end, what is only worth
// knowing now is dropped, what would be too late by then comes anyway.
type QuietHours struct {
	On       bool
	From, To time.Duration // since midnight; From later than To: across midnight
}

// ParseQuietHours reads "22:00-07:00"; "" or "off" is no quiet hours.
func ParseQuietHours(s string) (QuietHours, error) {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "off") {
		return QuietHours{}, nil
	}
	from, to, ok := strings.Cut(s, "-")
	if !ok {
		return QuietHours{}, fmt.Errorf("quiet hours are like 22:00-07:00, got %q", s)
	}
	f, err1 := clock(from)
	t, err2 := clock(to)
	if err1 != nil || err2 != nil || f == t {
		return QuietHours{}, fmt.Errorf("quiet hours are like 22:00-07:00, got %q", s)
	}
	return QuietHours{On: true, From: f, To: t}, nil
}

func clock(s string) (time.Duration, error) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return 0, err
	}
	return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute, nil
}

// Until says whether t falls in the quiet hours, and when they end.
func (q QuietHours) Until(t time.Time, loc *time.Location) (time.Time, bool) {
	if !q.On {
		return time.Time{}, false
	}
	if loc == nil {
		loc = time.UTC
	}
	local := t.In(loc)
	midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	since := local.Sub(midnight)
	end := func(day time.Time) time.Time {
		return time.Date(day.Year(), day.Month(), day.Day(), int(q.To/time.Hour), int(q.To%time.Hour/time.Minute), 0, 0, loc)
	}
	if q.From < q.To {
		if since >= q.From && since < q.To {
			return end(midnight), true
		}
		return time.Time{}, false
	}
	switch {
	case since >= q.From:
		return end(midnight.AddDate(0, 0, 1)), true
	case since < q.To:
		return end(midnight), true
	}
	return time.Time{}, false
}

// Pusher sends what the notifications table holds to people's phones.
//
// One pass: rows nobody has taken (pushed_at NULL) each get a delivery for
// every live phone of the person that has not switched the category off;
// due deliveries are sent in batches. A delivery is leased while it is sent,
// so a second pusher, or one that died, does not send it twice at once; what
// the push service could not take is tried again (15 s, 1 min, 5 min, then
// every 15 min) until the notification is too old to matter.
//
// With no Sender nothing is sent and nothing waits: rows are marked taken.
type Pusher struct {
	Pool     *pgxpool.Pool
	Sender   Sender
	Location *time.Location
	Quiet    QuietHours
	Log      *slog.Logger
	// Alert tells the admins that the school's push credentials are refused;
	// nil: only the log.
	Alert func(ctx context.Context, msg string)
	Now   func() time.Time // for tests; defaults to time.Now

	lastAlert time.Time
}

// Result counts what one pass did.
type Result struct {
	Skipped    int // taken with no sender
	Taken      int // notifications taken
	Deliveries int // deliveries made for them
	Sent       int
	Retried    int
	Failed     int
	Expired    int
}

func (r Result) any() bool { return r != Result{} }

func (p *Pusher) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// RunOnce does one pass.
func (p *Pusher) RunOnce(ctx context.Context) (Result, error) {
	var res Result
	now := p.now()
	if p.Sender == nil {
		n, err := pushdb.New(p.Pool).SkipUnpushed(ctx, ts(now))
		res.Skipped = int(n)
		return res, err
	}
	if err := p.fanOut(ctx, now, &res); err != nil {
		return res, fmt.Errorf("push: take notifications: %w", err)
	}
	for range maxSendsPerPass {
		n, err := p.sendBatch(ctx, &res)
		if err != nil {
			return res, err
		}
		if n < MaxBatch {
			break
		}
	}
	return res, nil
}

func (p *Pusher) fanOut(ctx context.Context, now time.Time, res *Result) error {
	until, night := p.Quiet.Until(now, p.Location)
	return pgx.BeginFunc(ctx, p.Pool, func(tx pgx.Tx) error {
		q := pushdb.New(tx)
		rows, err := q.ClaimNotifications(ctx, pushdb.ClaimNotificationsParams{Now: ts(now), BatchSize: claimBatch})
		if err != nil {
			return err
		}
		for _, r := range rows {
			res.Taken++
			expires := r.CreatedAt.Time.Add(defaultLife)
			if r.ExpiresAt.Valid {
				expires = r.ExpiresAt.Time
			}
			if !expires.After(now) {
				res.Expired++
				continue
			}
			category := CategoryOf(r.PersonKind, r.Kind, r.Category.String)
			var quietUntil pgtype.Timestamptz
			drop := false
			if night {
				switch {
				case onlyNow(category):
					drop = true
				case expires.After(until): // it can wait for the morning
					quietUntil = ts(until)
				}
			}
			var n int64
			if r.PersonKind == KindParent {
				n, err = q.FanOutParent(ctx, pushdb.FanOutParentParams{NotificationID: r.ID, QuietUntil: quietUntil, Now: ts(now),
					ExpiresAt: ts(expires), StudentClientID: r.PersonID, Device: r.DeviceID, Category: category, DropAtNight: drop})
			} else {
				n, err = q.FanOutPerson(ctx, pushdb.FanOutPersonParams{NotificationID: r.ID, QuietUntil: quietUntil, Now: ts(now),
					ExpiresAt: ts(expires), PersonKind: r.PersonKind, PersonID: r.PersonID, Category: category, DropAtNight: drop})
			}
			if err != nil {
				return err
			}
			res.Deliveries += int(n)
		}
		return nil
	})
}

// sendBatch sends up to MaxBatch due deliveries and says how many it claimed.
func (p *Pusher) sendBatch(ctx context.Context, res *Result) (int, error) {
	now := p.now()
	q := pushdb.New(p.Pool)
	ids, err := q.ClaimDeliveries(ctx, pushdb.ClaimDeliveriesParams{LeaseUntil: ts(now.Add(sendLease)), DueBefore: ts(now), BatchSize: MaxBatch})
	if err != nil {
		return 0, fmt.Errorf("push: claim deliveries: %w", err)
	}
	if len(ids) == 0 {
		return 0, nil
	}
	rows, err := q.DeliveryMessages(ctx, pushdb.DeliveryMessagesParams{Now: ts(now), Ids: ids})
	if err != nil {
		return len(ids), fmt.Errorf("push: read deliveries: %w", err)
	}
	msgs := make([]Message, 0, len(rows))
	sending := make([]pushdb.DeliveryMessagesRow, 0, len(rows))
	for _, r := range rows {
		switch {
		case !r.Live:
			res.Failed++
			err = q.EndDelivery(ctx, pushdb.EndDeliveryParams{ID: r.ID, Status: StatusFailed, LastError: text("the phone is no longer signed in"), At: ts(now)})
		case !r.ExpiresAt.Time.After(now):
			res.Expired++
			err = q.EndDelivery(ctx, pushdb.EndDeliveryParams{ID: r.ID, Status: StatusExpired, At: ts(now)})
		default:
			msgs = append(msgs, message(r, now))
			sending = append(sending, r)
		}
		if err != nil {
			return len(ids), fmt.Errorf("push: end delivery: %w", err)
		}
	}
	if len(msgs) == 0 {
		return len(ids), nil
	}
	tickets, sendErr := p.Sender.Send(ctx, msgs)
	if sendErr != nil {
		// The whole request failed: every one waits and is tried again.
		p.Log.Warn("push: not sent, will try again", "deliveries", len(sending), "err", sendErr)
		for _, r := range sending {
			res.Retried++
			if err := q.RetryDelivery(ctx, pushdb.RetryDeliveryParams{ID: r.ID, RetryAt: ts(now.Add(backoff(r.Attempts))), LastError: text(clip(sendErr.Error()))}); err != nil {
				return len(ids), fmt.Errorf("push: retry delivery: %w", err)
			}
		}
		return len(ids), nil
	}
	for i, r := range sending {
		t := tickets[i]
		if t.Err == "" {
			res.Sent++
			err = q.MarkSent(ctx, pushdb.MarkSentParams{ID: r.ID, TicketID: text(t.ID), At: ts(now)})
		} else {
			res.Failed++
			if t.Gone {
				if err := q.DisableDeviceOfDelivery(ctx, pushdb.DisableDeviceOfDeliveryParams{DeliveryID: r.ID, At: ts(now), Reason: text(clip(t.Err))}); err != nil {
					return len(ids), fmt.Errorf("push: disable device: %w", err)
				}
			}
			err = q.EndDelivery(ctx, pushdb.EndDeliveryParams{ID: r.ID, Status: StatusFailed, LastError: text(clip(t.Err)), At: ts(now)})
		}
		if err != nil {
			return len(ids), fmt.Errorf("push: record delivery: %w", err)
		}
	}
	return len(ids), nil
}

// message is a delivery as the push service takes it.
func message(r pushdb.DeliveryMessagesRow, now time.Time) Message {
	category := CategoryOf(r.PersonKind, r.Kind, r.Category.String)
	title, body := inLang(r.Title, r.Body, r.Texts, r.Lang)
	collapse := r.CollapseKey.String
	if collapse == "" {
		// Its own id: sent twice (a lease that ran out), it shows once.
		collapse = "n" + strconv.FormatInt(r.NotificationID, 10)
	}
	data := map[string]any{
		"v":    1,
		"nid":  r.NotificationID,
		"kind": r.Kind,
		"cat":  category,
		// Whose it is: a phone that shows someone else by now leaves it alone.
		"for": r.PersonKind + ":" + strconv.FormatInt(int64(r.PersonID), 10),
	}
	if r.Link.Valid {
		data["link"] = r.Link.String
	}
	badge := int(r.Unread)
	m := Message{To: r.Token, Title: title, Body: body, Data: data, Sound: "default", Priority: "high",
		TTL: max(60, int(r.ExpiresAt.Time.Sub(now)/time.Second)), Badge: &badge,
		CollapseID: collapse, Tag: collapse, ThreadID: category}
	// Android shows nothing for a channel the app has not made: the
	// category's own when the phone has it, else the general one, else Expo's
	// default.
	switch {
	case slices.Contains(r.Channels, category):
		m.ChannelID = category
	case slices.Contains(r.Channels, "general"):
		m.ChannelID = "general"
	}
	return m
}

func backoff(attempts int32) time.Duration {
	switch {
	case attempts <= 1:
		return 15 * time.Second
	case attempts == 2:
		return time.Minute
	case attempts == 3:
		return 5 * time.Minute
	}
	return 15 * time.Minute
}

func clip(s string) string {
	if len(s) > 300 {
		return s[:300]
	}
	return s
}

// CheckReceipts asks what became of the messages the push service took a
// while ago: delivered to Apple or Google, refused (a phone that is gone
// stops being sent to), or refused for the school's own credentials (the
// admins are told).
func (p *Pusher) CheckReceipts(ctx context.Context) (checked int, err error) {
	if p.Sender == nil {
		return 0, nil
	}
	now := p.now()
	q := pushdb.New(p.Pool)
	rows, err := q.SentForReceipts(ctx, pushdb.SentForReceiptsParams{SentBefore: ts(now.Add(-receiptAfter)), BatchSize: MaxReceipts})
	if err != nil {
		return 0, fmt.Errorf("push: read sent deliveries: %w", err)
	}
	if len(rows) > 0 {
		ids := make([]string, len(rows))
		byTicket := make(map[string]int64, len(rows))
		for i, r := range rows {
			ids[i] = r.TicketID.String
			byTicket[r.TicketID.String] = r.ID
		}
		receipts, err := p.Sender.Receipts(ctx, ids)
		if err != nil {
			return 0, err
		}
		for ticket, rc := range receipts {
			id, ok := byTicket[ticket]
			if !ok {
				continue
			}
			checked++
			end := pushdb.EndDeliveryParams{ID: id, Status: StatusDelivered, At: ts(now)}
			if rc.Err != "" {
				end.Status, end.LastError = StatusFailed, text(clip(rc.Err))
				if rc.Gone {
					if err := q.DisableDeviceOfDelivery(ctx, pushdb.DisableDeviceOfDeliveryParams{DeliveryID: id, At: ts(now), Reason: text(clip(rc.Err))}); err != nil {
						return checked, fmt.Errorf("push: disable device: %w", err)
					}
				}
				if rc.Credentials {
					p.alert(ctx, now, rc.Err)
				}
			}
			if err := q.EndDelivery(ctx, end); err != nil {
				return checked, fmt.Errorf("push: record receipt: %w", err)
			}
		}
	}
	if _, err := q.GiveUpReceipts(ctx, pushdb.GiveUpReceiptsParams{At: ts(now), SentBefore: ts(now.Add(-receiptGiveUp))}); err != nil {
		return checked, fmt.Errorf("push: old receipts: %w", err)
	}
	return checked, nil
}

func (p *Pusher) alert(ctx context.Context, now time.Time, reason string) {
	p.Log.Error("push: the push credentials are refused", "reason", reason)
	if p.Alert == nil || now.Sub(p.lastAlert) < alertEvery {
		return
	}
	p.lastAlert = now
	p.Alert(ctx, "Push notifications are not reaching phones: Apple or Google refused the app's push credentials ("+reason+"). Check them with `eas credentials`.")
}

// Prune deletes what has no use any more: old deliveries, and old
// notifications that were pushed only.
func (p *Pusher) Prune(ctx context.Context) (int64, error) {
	now := p.now()
	q := pushdb.New(p.Pool)
	a, err := q.PruneDeliveries(ctx, ts(now.Add(-keepDeliveries)))
	if err != nil {
		return 0, fmt.Errorf("push: prune deliveries: %w", err)
	}
	b, err := q.PrunePushOnly(ctx, ts(now.Add(-keepPushOnly)))
	if err != nil {
		return a, fmt.Errorf("push: prune notifications: %w", err)
	}
	return a + b, nil
}

// Loop runs passes until ctx is done, with the receipts and the pruning at
// their own pace.
func (p *Pusher) Loop(ctx context.Context, every time.Duration) {
	var lastReceipts, lastPrune time.Time
	for {
		res, err := p.RunOnce(ctx)
		switch {
		case err != nil && ctx.Err() == nil:
			p.Log.Error("push: pass", "err", err)
		case res.any():
			p.Log.Info("push: pass", "taken", res.Taken, "deliveries", res.Deliveries, "sent", res.Sent,
				"retried", res.Retried, "failed", res.Failed, "expired", res.Expired, "skipped", res.Skipped)
		}
		now := p.now()
		if now.Sub(lastReceipts) >= receiptsEvery {
			lastReceipts = now
			if n, err := p.CheckReceipts(ctx); err != nil && ctx.Err() == nil {
				p.Log.Error("push: receipts", "err", err)
			} else if n > 0 {
				p.Log.Info("push: receipts read", "deliveries", n)
			}
		}
		if now.Sub(lastPrune) >= pruneEvery {
			lastPrune = now
			if n, err := p.Prune(ctx); err != nil && ctx.Err() == nil {
				p.Log.Error("push: prune", "err", err)
			} else if n > 0 {
				p.Log.Info("push: old rows deleted", "rows", n)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}
