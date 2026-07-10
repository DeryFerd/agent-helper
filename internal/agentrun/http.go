package agentrun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bepitulaz/agent-helper/internal/output"
)

// transientError marks a failure worth retrying (rate limit, request timeout,
// 5xx, network blip, truncated body). Fatal errors (bad key, bad request) are
// returned bare. retryAfter carries the server's Retry-After request, when
// one accompanied the failure; zero means the server expressed no preference.
type transientError struct {
	err        error
	retryAfter time.Duration
}

func (e *transientError) Error() string { return e.err.Error() }
func (e *transientError) Unwrap() error { return e.err }

// isTransient reports whether err is a retry-worthy failure.
func isTransient(err error) bool {
	var te *transientError
	return errors.As(err, &te)
}

// retryAfterOf extracts the server-requested retry delay from a transient
// error, or zero.
func retryAfterOf(err error) time.Duration {
	var te *transientError
	if errors.As(err, &te) {
		return te.retryAfter
	}
	return 0
}

// stripTransient removes a leading transientError marker so a terminal wrapper
// built around err no longer reports as transient (isTransient == false), while
// still preserving the underlying cause for errors.Is/As.
func stripTransient(err error) error {
	var te *transientError
	if errors.As(err, &te) {
		return te.err
	}
	return err
}

// transientStatus reports whether an HTTP status is worth retrying: request
// timeout (408), too early (425), rate limit (429), or any 5xx.
func transientStatus(code int) bool {
	switch code {
	case http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests:
		return true
	}
	return code >= 500
}

// statusError maps a non-2xx status to an error, appending a short slice of the
// response body so Exa's own detail (e.g. "invalid outputSchema: …") reaches the
// user instead of a bare HTTP code. Retryable statuses (see transientStatus) are
// marked transient; auth/payment/bad-request and other 4xx are fatal.
func statusError(action string, resp *http.Response) error {
	code := resp.StatusCode
	if code >= 200 && code < 300 {
		return nil
	}

	msg := fmt.Sprintf("exa agent: %s: ", action)
	switch {
	case code == http.StatusUnauthorized || code == http.StatusForbidden: // 401/403
		msg += fmt.Sprintf("unauthorized (HTTP %d) — check EXA_API_KEY", code)
	case code == http.StatusPaymentRequired: // 402
		msg += fmt.Sprintf("payment required (HTTP %d) — Exa credits/limit exhausted", code)
	case code == http.StatusBadRequest || code == http.StatusUnprocessableEntity: // 400/422
		msg += fmt.Sprintf("request rejected (HTTP %d)", code)
	case code == http.StatusRequestTimeout || code == http.StatusTooEarly: // 408/425
		msg += fmt.Sprintf("temporarily unavailable (HTTP %d)", code)
	case code == http.StatusTooManyRequests: // 429
		msg += fmt.Sprintf("rate limited (HTTP %d)", code)
	case code >= 500: // 5xx
		msg += fmt.Sprintf("server error (HTTP %d)", code)
	default:
		msg += fmt.Sprintf("unexpected HTTP %d", code)
	}
	if detail := bodySnippet(resp.Body); detail != "" {
		msg += ": " + detail
	}

	err := errors.New(msg)
	if transientStatus(code) {
		return &transientError{err: err, retryAfter: parseRetryAfter(resp.Header.Get("Retry-After"))}
	}
	return err
}

// maxRetryAfter clamps a server-requested delay: an absurd Retry-After must
// not park the retry loop (the context deadline would still fire, but only
// after silently wasting the whole budget).
const maxRetryAfter = time.Minute

// parseRetryAfter parses a Retry-After header — delay-seconds or an HTTP
// date — returning 0 for absent or malformed values.
func parseRetryAfter(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs <= 0 {
			return 0
		}
		return min(time.Duration(secs)*time.Second, maxRetryAfter)
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return min(d, maxRetryAfter)
		}
	}
	return 0
}

// bodySnippet reads a short, single-line slice of a response body for use in an
// error message. It caps the read and collapses whitespace and control
// characters so a multi-line (or hostile) HTML/JSON error page stays compact,
// on one line, and free of terminal escape sequences.
func bodySnippet(body io.Reader) string {
	const snippetLimit = 512
	data, _ := io.ReadAll(io.LimitReader(body, snippetLimit))
	return output.Line(string(data))
}

// sleep waits d, or returns early with the context error if the context ends
// first. It never busy-waits.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
