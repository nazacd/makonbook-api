// Package r2 reads and writes objects in Cloudflare R2 (S3-compatible),
// signing each request with AWS Signature Version 4. Writing (Put) is only
// ever done to MakonBook's own bucket; SAT MAKON's bucket gets a read-only key.
package r2

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrNotFound means the bucket has no such object.
var ErrNotFound = errors.New("r2: no such object")

// maxObject bounds what is read into memory (figures are small screenshots).
const maxObject = 15 << 20

// Client reads one bucket.
type Client struct {
	Endpoint  string // e.g. https://<account>.r2.cloudflarestorage.com
	Bucket    string
	Region    string // "auto" for R2
	AccessKey string
	SecretKey string
	HTTP      *http.Client
	Now       func() time.Time // for tests
}

// Object is a downloaded object.
type Object struct {
	Body        []byte
	ContentType string
}

// Get downloads an object of up to 15 MB.
func (c *Client) Get(ctx context.Context, key string) (Object, error) {
	return c.GetUpTo(ctx, key, maxObject)
}

// GetUpTo downloads an object of up to max bytes (a test's original PDF).
func (c *Client) GetUpTo(ctx context.Context, key string, max int64) (Object, error) {
	resp, err := c.do(ctx, http.MethodGet, key, nil, "")
	if err != nil {
		return Object{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return Object{}, ErrNotFound
	case resp.StatusCode != http.StatusOK:
		return Object{}, fmt.Errorf("r2: status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return Object{}, fmt.Errorf("r2: %w", err)
	}
	if int64(len(body)) > max {
		return Object{}, errors.New("r2: object too large")
	}
	return Object{Body: body, ContentType: resp.Header.Get("Content-Type")}, nil
}

// Put uploads an object, replacing any with the same key.
func (c *Client) Put(ctx context.Context, key string, body []byte, contentType string) error {
	resp, err := c.do(ctx, http.MethodPut, key, body, contentType)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("r2: put: status %d", resp.StatusCode)
	}
	return nil
}

// Delete removes an object; one that isn't there is no error.
func (c *Client) Delete(ctx context.Context, key string) error {
	resp, err := c.do(ctx, http.MethodDelete, key, nil, "")
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("r2: delete: status %d", resp.StatusCode)
	}
	return nil
}

// PresignGet returns a URL that downloads key without credentials until it
// expires (SigV4 query signing; R2 accepts up to 7 days).
func (c *Client) PresignGet(key string, expires time.Duration) (string, error) {
	base, err := url.Parse(strings.TrimRight(c.Endpoint, "/"))
	if err != nil || base.Host == "" {
		return "", errors.New("r2: invalid endpoint")
	}
	path := "/" + escapePath(c.Bucket) + "/" + escapePath(key)
	return base.Scheme + "://" + base.Host + path + "?" + c.presignQuery(base.Host, path, expires), nil
}

// presignQuery is the signed query string of a GET of the escaped path on host.
func (c *Client) presignQuery(host, escapedPath string, expires time.Duration) string {
	t := c.now().UTC()
	stamp, day := t.Format("20060102T150405Z"), t.Format("20060102")
	scope := day + "/" + c.region() + "/s3/aws4_request"
	// Already in canonical (sorted, escaped) order.
	query := "X-Amz-Algorithm=AWS4-HMAC-SHA256" +
		"&X-Amz-Credential=" + url.QueryEscape(c.AccessKey+"/"+scope) +
		"&X-Amz-Date=" + stamp +
		"&X-Amz-Expires=" + strconv.Itoa(int(expires/time.Second)) +
		"&X-Amz-SignedHeaders=host"
	canonical := strings.Join([]string{
		http.MethodGet, escapedPath, query, "host:" + host, "", "host", "UNSIGNED-PAYLOAD",
	}, "\n")
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + hexSHA(canonical)
	return query + "&X-Amz-Signature=" + hex.EncodeToString(mac(c.signingKey(day), toSign))
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) region() string {
	if c.Region == "" {
		return "auto"
	}
	return c.Region
}

func (c *Client) signingKey(day string) []byte {
	key := mac([]byte("AWS4"+c.SecretKey), day)
	for _, part := range []string{c.region(), "s3", "aws4_request"} {
		key = mac(key, part)
	}
	return key
}

func (c *Client) do(ctx context.Context, method, key string, body []byte, contentType string) (*http.Response, error) {
	base, err := url.Parse(strings.TrimRight(c.Endpoint, "/"))
	if err != nil || base.Host == "" {
		return nil, errors.New("r2: invalid endpoint")
	}
	path := "/" + escapePath(c.Bucket) + "/" + escapePath(key)
	u := *base
	u.Path, _ = url.PathUnescape(path)
	u.RawPath = path
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return nil, fmt.Errorf("r2: %w", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	c.sign(req, path, hexSHA(string(body)))

	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // drop the URL
		}
		return nil, fmt.Errorf("r2: %w", err)
	}
	return resp, nil
}

// sign adds the SigV4 headers for a request to the escaped path whose body
// has the given SHA-256 (hex).
func (c *Client) sign(req *http.Request, escapedPath, payload string) {
	t := c.now().UTC()
	stamp, day := t.Format("20060102T150405Z"), t.Format("20060102")
	req.Header.Set("x-amz-date", stamp)
	req.Header.Set("x-amz-content-sha256", payload)

	signed := "host;x-amz-content-sha256;x-amz-date"
	canonical := strings.Join([]string{
		req.Method, escapedPath, "",
		"host:" + req.URL.Host, "x-amz-content-sha256:" + payload, "x-amz-date:" + stamp, "",
		signed, payload,
	}, "\n")
	scope := day + "/" + c.region() + "/s3/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + hexSHA(canonical)
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		c.AccessKey, scope, signed, hex.EncodeToString(mac(c.signingKey(day), toSign))))
}

// escapePath percent-encodes everything but unreserved characters and "/".
func escapePath(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '/' || ch == '-' || ch == '_' || ch == '.' || ch == '~' ||
			('A' <= ch && ch <= 'Z') || ('a' <= ch && ch <= 'z') || ('0' <= ch && ch <= '9') {
			b.WriteByte(ch)
		} else {
			fmt.Fprintf(&b, "%%%02X", ch)
		}
	}
	return b.String()
}

func mac(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}

func hexSHA(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}
