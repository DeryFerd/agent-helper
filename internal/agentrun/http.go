package agentrun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// transientError marks a failure worth retrying while polling (rate limit, 5xx,
// network blip). Fatal errors (bad key, bad request) are returned bare.
type transientError struct{ err error }

func (e *transientError) Error() string { return e.err.Error() }
func (e *transientError) Unwrap() error { return e.err }

// isTransient reports whether err is a retry-worthy polling failure.
func isTransient(err error) bool {
	var te *transientError
	return errors.As(err, &te)
}

// statusError maps a non-2xx status to an error, appending a short slice of the
// response body so Exa's own detail (e.g. "invalid outputSchema: …") reaches the
// user instead of a bare HTTP code. Rate limits and 5xx are marked transient
// (retryable during polling); auth/payment/bad-request are fatal.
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
	if code == http.StatusTooManyRequests || code >= 500 {
		return &transientError{err: err} // retryable while polling
	}
	return err
}

// bodySnippet reads a short, single-line slice of a response body for use in an
// error message. It caps the read and collapses whitespace so a multi-line HTML
// or JSON error page stays compact and on one line.
func bodySnippet(body io.Reader) string {
	const snippetLimit = 512
	data, _ := io.ReadAll(io.LimitReader(body, snippetLimit))
	return strings.Join(strings.Fields(string(data)), " ")
}

// drainClose drains and closes a response body so the keep-alive connection can be
// reused, then closed. Safe to defer immediately after a successful Do.
func drainClose(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, maxResponseBytes))
	_ = body.Close()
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
