// Package hollihop is a client for the HolliHop CRM API v2, limited to the
// methods MakonBook needs: reads for the sync, and one write,
// SetStudentPasses, used only by the attendance writer (spec 8.6).
//
// The auth key travels in the query string, so this package never lets a
// request URL reach an error message or a log line.
package hollihop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// PageSize is how many rows each paged request asks for (HolliHop allows up
// to 10 000; smaller pages keep single responses modest).
const PageSize = 1000

// Client calls HolliHop. Create it with New.
type Client struct {
	baseURL  string
	authKey  string
	http     *http.Client
	retries  int
	backoff  time.Duration
	pageSize int
}

// Option customises a Client.
type Option func(*Client)

// WithHTTPClient replaces the default HTTP client (60 s timeout).
func WithHTTPClient(h *http.Client) Option { return func(c *Client) { c.http = h } }

// WithRetry sets how many times a failed request is retried and the initial
// backoff, which doubles on each attempt. Defaults: 3 retries, 2 s.
func WithRetry(retries int, backoff time.Duration) Option {
	return func(c *Client) { c.retries, c.backoff = retries, backoff }
}

// WithPageSize overrides PageSize; used by tests to exercise paging.
func WithPageSize(n int) Option { return func(c *Client) { c.pageSize = n } }

// New returns a client for baseURL, e.g. "https://school.t8s.ru/Api/V2".
func New(baseURL, authKey string, opts ...Option) *Client {
	c := &Client{
		baseURL:  strings.TrimRight(baseURL, "/"),
		authKey:  authKey,
		http:     &http.Client{Timeout: 60 * time.Second},
		retries:  3,
		backoff:  2 * time.Second,
		pageSize: PageSize,
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

// GetTeachers returns every teacher, fired ones included.
func (c *Client) GetTeachers(ctx context.Context) ([]Teacher, error) {
	var out []Teacher
	err := c.paged(ctx, "GetTeachers", nil, func(body []byte) (int, error) {
		var r struct{ Teachers []Teacher }
		if err := json.Unmarshal(body, &r); err != nil {
			return 0, err
		}
		out = append(out, r.Teachers...)
		return len(r.Teachers), nil
	})
	return out, err
}

// GetEdUnits returns every group with its schedule items.
func (c *Client) GetEdUnits(ctx context.Context) ([]EdUnit, error) {
	var out []EdUnit
	err := c.paged(ctx, "GetEdUnits", nil, func(body []byte) (int, error) {
		var r struct{ EdUnits []EdUnit }
		if err := json.Unmarshal(body, &r); err != nil {
			return 0, err
		}
		out = append(out, r.EdUnits...)
		return len(r.EdUnits), nil
	})
	return out, err
}

// GetLessonDays returns each group's lesson days between from and to
// (inclusive, "2006-01-02"). Groups without lessons in the range may be left
// out or come with no days.
func (c *Client) GetLessonDays(ctx context.Context, from, to string) ([]EdUnitDays, error) {
	var out []EdUnitDays
	params := url.Values{"queryDays": {"true"}, "dateFrom": {from}, "dateTo": {to}}
	err := c.paged(ctx, "GetEdUnits", params, func(body []byte) (int, error) {
		var r struct{ EdUnits []EdUnitDays }
		if err := json.Unmarshal(body, &r); err != nil {
			return 0, err
		}
		out = append(out, r.EdUnits...)
		return len(r.EdUnits), nil
	})
	return out, err
}

// GetStudents returns students of every status. With a non-empty
// updatedSince (a value previously returned as `now`), only students whose
// status, contacts or assignees changed since then are returned — HolliHop
// does not count name changes.
//
// `now` is HolliHop's server time at the first page; pass it back as the next
// updatedSince so nothing that changes during paging is missed.
func (c *Client) GetStudents(ctx context.Context, updatedSince string) (students []Student, now string, err error) {
	params := url.Values{}
	if updatedSince != "" {
		params.Set("lastUpdatedFrom", updatedSince)
	}
	err = c.paged(ctx, "GetStudents", params, func(body []byte) (int, error) {
		var r struct {
			Students []Student
			Now      string
		}
		if err := json.Unmarshal(body, &r); err != nil {
			return 0, err
		}
		if now == "" {
			now = r.Now
		}
		students = append(students, r.Students...)
		return len(r.Students), nil
	})
	if err == nil && now == "" {
		err = errors.New("hollihop: GetStudents response has no Now timestamp")
	}
	return students, now, err
}

// GetEdUnitStudents returns enrollments with status Normal. HolliHop returns
// the full history; callers filter by date.
func (c *Client) GetEdUnitStudents(ctx context.Context) ([]EdUnitStudent, error) {
	var out []EdUnitStudent
	params := url.Values{"statuses": {"Normal"}}
	err := c.paged(ctx, "GetEdUnitStudents", params, func(body []byte) (int, error) {
		var r struct{ EdUnitStudents []EdUnitStudent }
		if err := json.Unmarshal(body, &r); err != nil {
			return 0, err
		}
		out = append(out, r.EdUnitStudents...)
		return len(r.EdUnitStudents), nil
	})
	return out, err
}

// GetEnrollmentHistory returns enrollments of every status, past ones
// included, of one student (by ClientId) or, with 0, of everyone: who taught
// a student before an SAT sitting (spec 37).
func (c *Client) GetEnrollmentHistory(ctx context.Context, clientID int32) ([]EdUnitStudent, error) {
	var out []EdUnitStudent
	params := url.Values{}
	if clientID != 0 {
		params.Set("studentClientId", strconv.Itoa(int(clientID)))
	}
	err := c.paged(ctx, "GetEdUnitStudents", params, func(body []byte) (int, error) {
		var r struct{ EdUnitStudents []EdUnitStudent }
		if err := json.Unmarshal(body, &r); err != nil {
			return 0, err
		}
		out = append(out, r.EdUnitStudents...)
		return len(r.EdUnitStudents), nil
	})
	return out, err
}

// GetStudentDays returns each enrollment's lesson days between from and to
// (inclusive, "2006-01-02") with HolliHop's attendance marks.
func (c *Client) GetStudentDays(ctx context.Context, from, to string) ([]EdUnitStudentDays, error) {
	var out []EdUnitStudentDays
	params := url.Values{"statuses": {"Normal"}, "queryDays": {"true"}, "dateFrom": {from}, "dateTo": {to}}
	err := c.paged(ctx, "GetEdUnitStudents", params, func(body []byte) (int, error) {
		var r struct{ EdUnitStudents []EdUnitStudentDays }
		if err := json.Unmarshal(body, &r); err != nil {
			return 0, err
		}
		out = append(out, r.EdUnitStudents...)
		return len(r.EdUnitStudents), nil
	})
	return out, err
}

// GetLeads returns the leads of HolliHop's CRM made since createdFrom
// ("2006-01-02", UTC): those who got in touch, with where each stands now;
// the school books trial lessons there and keeps whether they came (spec 38).
func (c *Client) GetLeads(ctx context.Context, createdFrom string) ([]Lead, error) {
	var out []Lead
	params := url.Values{"createdFrom": {createdFrom}}
	err := c.paged(ctx, "GetLeads", params, func(body []byte) (int, error) {
		var r struct{ Leads []Lead }
		if err := json.Unmarshal(body, &r); err != nil {
			return 0, err
		}
		out = append(out, r.Leads...)
		return len(r.Leads), nil
	})
	return out, err
}

// GetLeadStatuses returns the CRM's lead statuses in the order its settings
// give them.
func (c *Client) GetLeadStatuses(ctx context.Context) ([]LeadStatus, error) {
	body, err := c.get(ctx, "GetLeadStatuses", url.Values{})
	if err != nil {
		return nil, err
	}
	var r struct{ Statuses []LeadStatus }
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("hollihop GetLeadStatuses: decode response: %w", err)
	}
	return r.Statuses, nil
}

// paged calls method with skip/take until a page comes back short. decode
// appends the page's rows and returns how many there were.
func (c *Client) paged(ctx context.Context, method string, params url.Values, decode func([]byte) (int, error)) error {
	for skip := 0; ; skip += c.pageSize {
		p := url.Values{}
		for k, v := range params {
			p[k] = v
		}
		p.Set("skip", strconv.Itoa(skip))
		p.Set("take", strconv.Itoa(c.pageSize))

		body, err := c.get(ctx, method, p)
		if err != nil {
			return err
		}
		n, err := decode(body)
		if err != nil {
			return fmt.Errorf("hollihop %s: decode response: %w", method, err)
		}
		if n < c.pageSize {
			return nil
		}
	}
}

// get performs one GET with retries on network errors, 5xx, 429 and
// HolliHop's rate-limit message.
func (c *Client) get(ctx context.Context, method string, params url.Values) ([]byte, error) {
	return c.call(ctx, http.MethodGet, method, params, nil)
}

// call performs a request with retries. body, if not nil, is sent as JSON.
func (c *Client) call(ctx context.Context, httpMethod, method string, params url.Values, body []byte) ([]byte, error) {
	params.Set("authkey", c.authKey)
	u := c.baseURL + "/" + method + "?" + params.Encode()

	backoff := c.backoff
	var lastErr error
	for attempt := 0; attempt <= c.retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, fmt.Errorf("hollihop %s: %w (last error: %w)", method, ctx.Err(), lastErr)
			case <-time.After(backoff):
			}
			backoff *= 2
		}

		resp, retry, err := c.do(ctx, httpMethod, u, body)
		if err == nil {
			return resp, nil
		}
		lastErr = fmt.Errorf("hollihop %s: %w", method, err)
		if !retry || ctx.Err() != nil {
			return nil, lastErr
		}
	}
	return nil, lastErr
}

// do performs a single request. Errors never contain the URL.
func (c *Client) do(ctx context.Context, httpMethod, u string, reqBody []byte) (body []byte, retry bool, err error) {
	var rd io.Reader
	if reqBody != nil {
		rd = bytes.NewReader(reqBody)
	}
	req, err := http.NewRequestWithContext(ctx, httpMethod, u, rd)
	if err != nil {
		return nil, false, errors.New("build request: invalid base URL")
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // drop the URL, which carries the auth key
		}
		return nil, true, err
	}
	defer func() { _ = resp.Body.Close() }()

	body, err = io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if err != nil {
		return nil, true, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		// A refused key stays refused: asking again only delays the alert.
		retry := (resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests) && !keyRefused(resp.StatusCode, body)
		return nil, retry, statusError(resp.StatusCode, body)
	}
	if strings.Contains(string(body[:min(len(body), 512)]), "Requests limit is exceeded") {
		return nil, true, errors.New("rate limit exceeded")
	}
	return body, false, nil
}

// ErrKeyRefused means HolliHop doesn't accept the API key (HOLLIHOP_AUTHKEY):
// it was regenerated, revoked or expired, or its HolliHop user was changed.
// The error says what to do, because it reaches admins as a sync alert.
var ErrKeyRefused = errors.New("HolliHop refused the API key: put a valid one in HOLLIHOP_AUTHKEY (the API's .env on the server) and restart with docker compose up -d")

// keyRefused tells a refused key from other failures: HTTP 401, or HolliHop's
// "unauthorized operation, log in again" (Попытка выполнить несанкционированную
// операцию … выполните повторный вход), which it may send with another status.
func keyRefused(code int, body []byte) bool {
	if code == http.StatusUnauthorized {
		return true
	}
	s := string(body[:min(len(body), 2048)])
	return code >= 400 && (strings.Contains(s, "несанкционированную операцию") || strings.Contains(s, "повторный вход"))
}

// statusError describes a failed response for logs and admin alerts. When
// HolliHop is down its web server answers with an HTML page; quoting that
// page tells nobody anything, so it is summarised instead.
func statusError(code int, body []byte) error {
	status := fmt.Sprintf("status %d %s", code, http.StatusText(code))
	s := strings.TrimSpace(strings.TrimPrefix(string(body), "\ufeff"))
	switch {
	case keyRefused(code, body):
		return fmt.Errorf("%s: %w", status, ErrKeyRefused)
	case strings.HasPrefix(s, "<") && code >= 500:
		return fmt.Errorf("%s: HolliHop is down or under maintenance", status)
	case strings.HasPrefix(s, "<"):
		return fmt.Errorf("%s: HolliHop answered with a web page, not the API", status)
	case s == "":
		return errors.New(status)
	}
	return fmt.Errorf("%s: %s", status, snippet(body))
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// StudentPass is one row of SetStudentPasses: a student's attendance on one
// lesson day. Payable and Description are left out unless set, which tells
// HolliHop to leave them unchanged.
type StudentPass struct {
	Date                      string `json:"Date"` // "2006-01-02"
	EdUnitID                  int32  `json:"EdUnitId"`
	StudentClientID           int32  `json:"StudentClientId"`
	Pass                      bool   `json:"Pass"` // true = absent
	Payable                   *bool  `json:"Payable,omitempty"`
	OverwriteAcceptedManually bool   `json:"OverwriteAcceptedManually"`
}

// PassError is HolliHop's complaint about one row of SetStudentPasses.
type PassError struct {
	Type            string `json:"errorType"`
	Message         string `json:"errorMessage"`
	Date            string `json:"Date"`
	EdUnitID        int32  `json:"EdUnitId"`
	StudentClientID int32  `json:"StudentClientId"`
}

// Messages HolliHop uses for rows it didn't change.
const (
	// PassUnchanged: the row already had this state — a success.
	PassUnchanged = "The pass and payable state will not be changed"
	// PassSetManually: an admin set this day by hand; with
	// OverwriteAcceptedManually=false their entry stands.
	PassSetManually = "The day info was set manually"
)

// SetStudentPasses writes attendance. The call as a whole succeeds or fails
// (network, HTTP status); rows HolliHop didn't apply come back as PassErrors.
func (c *Client) SetStudentPasses(ctx context.Context, rows []StudentPass) ([]PassError, error) {
	body, err := json.Marshal(rows)
	if err != nil {
		return nil, err
	}
	resp, err := c.call(ctx, http.MethodPost, "SetStudentPasses", url.Values{}, body)
	if err != nil {
		return nil, err
	}
	var r struct{ Errors []PassError }
	if len(bytes.TrimSpace(resp)) > 0 {
		if err := json.Unmarshal(resp, &r); err != nil {
			return nil, fmt.Errorf("hollihop SetStudentPasses: decode response: %w", err)
		}
	}
	return r.Errors, nil
}
