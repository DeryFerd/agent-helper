// Package httpx builds the shared HTTP client used by provider calls.
package httpx

import (
	"net/http"
	"time"
)

// New returns an *http.Client tuned for short-lived API calls. It sets no
// per-request Timeout on purpose: the overall deadline is enforced by the
// caller's context so that one budget spans the primary request and any
// fallback. Transport-level timeouts guard against stuck connections.
func New() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			MaxIdleConns:          10,
			IdleConnTimeout:       30 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		},
	}
}
