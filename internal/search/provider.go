package search

import (
	"context"
	"errors"
	"fmt"
)

// Query is the normalized input handed to a provider.
type Query struct {
	Terms string
	Count int
	// Category selects an Exa vertical: "" (general web), "people", or "company".
	// Brave ignores it and always performs a general web search.
	Category string
}

// Provider is a single search backend (e.g. Exa or Brave).
type Provider interface {
	Name() string
	Search(ctx context.Context, q Query) (*Response, error)
}

// QuotaError signals a provider is unavailable due to quota, rate limiting, or
// auth problems — conditions under which falling back to another provider is
// warranted. It never carries secret values.
type QuotaError struct {
	Provider   string
	Status     int    // 402, 429, 401/403, or 0 when the key is missing
	Reason     string // payment_required | rate_limited | unauthorized | missing_api_key
	RetryAfter string // value of the Retry-After header, when present
}

func (e *QuotaError) Error() string {
	if e.Status == 0 {
		return fmt.Sprintf("%s unavailable: %s", e.Provider, e.Reason)
	}
	return fmt.Sprintf("%s unavailable: %s (HTTP %d)", e.Provider, e.Reason, e.Status)
}

// badRequestError marks a non-retryable client error (HTTP 400/422): the same
// malformed request would be rejected by any provider, so we do not fall back.
type badRequestError struct {
	Provider string
	Status   int
}

func (e *badRequestError) Error() string {
	return fmt.Sprintf("%s rejected the request (HTTP %d)", e.Provider, e.Status)
}

// ErrNoProvider is returned when no usable provider is configured.
var ErrNoProvider = errors.New("no search provider configured; set EXA_API_KEY and/or BRAVE_API_KEY")

// ConfigError is a user-fixable misconfiguration (maps to the config exit code).
type ConfigError struct{ Msg string }

func (e *ConfigError) Error() string { return e.Msg }

// UsageError signals bad invocation (missing query, bad flag). Maps to the usage
// exit code. It lives here because the search module is the only command today;
// promote to a shared package when more modules are added.
type UsageError struct{ Msg string }

func (e *UsageError) Error() string { return e.Msg }

// shouldFallback reports whether an error from one provider warrants trying the
// next. Quota/limit/auth conditions and transient failures fall back; genuine
// bad-request errors and context cancellation/deadline do not.
func shouldFallback(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var qe *QuotaError
	if errors.As(err, &qe) {
		return true
	}
	var be *badRequestError
	if errors.As(err, &be) {
		return false
	}
	// Transient (network, 5xx, decode) — give the next provider a chance.
	return true
}
