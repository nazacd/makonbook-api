// Package delivery tells a message that surely wasn't sent from one that may
// have been: a gateway that refused it, or was never reached, against a
// timeout or a connection lost after the request left. Only the first may
// be tried again without the risk of sending it twice (spec 43.4).
package delivery

import (
	"errors"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
)

type notSent struct{ err error }

func (e *notSent) Error() string { return e.err.Error() }
func (e *notSent) Unwrap() error { return e.err }

// NotSent marks an error as a clear refusal: the message wasn't sent.
func NotSent(err error) error {
	if err == nil {
		return nil
	}
	return &notSent{err}
}

// IsNotSent says whether err is a clear refusal. Any other error leaves
// open whether the message went.
func IsNotSent(err error) bool {
	var e *notSent
	return errors.As(err, &e)
}

// Do sends a request; its error is a NotSent one when no connection was made
// (refused, no such host, the TLS handshake failed), so nothing left.
func Do(c *http.Client, req *http.Request) (*http.Response, error) {
	var connected atomic.Bool
	trace := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }}
	resp, err := c.Do(req.WithContext(httptrace.WithClientTrace(req.Context(), trace))) //nolint:gosec // the gateways' own addresses
	if err != nil && !connected.Load() {
		return nil, NotSent(err)
	}
	return resp, err
}

// Refused says whether a gateway's status (not a 2xx) is a clear refusal: a
// proxy's 502 and 504 and a 408 are not, since what is behind it may have
// taken the message.
func Refused(status int) bool {
	switch status {
	case http.StatusRequestTimeout, http.StatusBadGateway, http.StatusGatewayTimeout:
		return false
	}
	return status >= 300
}
