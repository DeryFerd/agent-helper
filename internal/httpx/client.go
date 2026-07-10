// Package httpx builds the shared HTTP client used by provider calls.
package httpx

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ValidateKeyedBaseURL checks an endpoint override that will receive an API
// key: it must be https, so the key never travels unencrypted. Plain http is
// allowed for loopback hosts only (local proxies, httptest). An empty value
// is fine — it means "use the default endpoint". The returned error is plain;
// callers wrap it in their config-error type for exit-code mapping.
func ValidateKeyedBaseURL(envName, raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%s: invalid URL: %v", envName, err)
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		switch u.Hostname() {
		case "localhost", "127.0.0.1", "::1":
			return nil
		}
		return fmt.Errorf("%s: plain http would send the API key unencrypted; use https (http is allowed only for localhost)", envName)
	default:
		return fmt.Errorf("%s: unsupported scheme %q (want https)", envName, u.Scheme)
	}
}

// sensitiveHeaders are credential-bearing headers that must not follow a
// redirect to a different host. Go's own redirect logic strips only
// Authorization/Cookie/Www-Authenticate; the custom API-key headers our
// providers use (x-api-key, X-Subscription-Token) would otherwise be
// re-sent to whatever host a 3xx Location points at.
var sensitiveHeaders = []string{"Authorization", "Cookie", "X-Api-Key", "X-Subscription-Token"}

// New returns an *http.Client tuned for short-lived API calls. It sets no
// per-request Timeout on purpose: the overall deadline is enforced by the
// caller's context so that one budget spans the primary request and any
// fallback. Transport-level timeouts guard against stuck connections.
//
// Redirects are followed (the GTFS feed host may legitimately redirect to a
// CDN), but credential headers are stripped as soon as a redirect leaves the
// original host, so a compromised or misconfigured provider cannot bounce a
// request — API key included — to a third party.
func New() *http.Client {
	return &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			if !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
				for _, h := range sensitiveHeaders {
					req.Header.Del(h)
				}
			}
			return nil
		},
		Transport: &http.Transport{
			MaxIdleConns:          10,
			IdleConnTimeout:       30 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		},
	}
}
