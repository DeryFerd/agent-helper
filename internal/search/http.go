package search

import (
	"fmt"
	"net/http"
)

// classifyStatus maps a non-2xx HTTP status to a typed error that drives the
// fallback policy. It returns nil for 2xx.
func classifyStatus(provider string, resp *http.Response) error {
	code := resp.StatusCode
	switch {
	case code >= 200 && code < 300:
		return nil
	case code == http.StatusPaymentRequired: // 402 — credits/monthly limit exhausted
		return &QuotaError{Provider: provider, Status: code, Reason: "payment_required"}
	case code == http.StatusTooManyRequests: // 429 — rate limited
		return &QuotaError{Provider: provider, Status: code, Reason: "rate_limited", RetryAfter: resp.Header.Get("Retry-After")}
	case code == http.StatusUnauthorized || code == http.StatusForbidden: // 401/403 — bad/missing key
		return &QuotaError{Provider: provider, Status: code, Reason: "unauthorized"}
	case code == http.StatusBadRequest || code == http.StatusUnprocessableEntity: // 400/422
		return &badRequestError{Provider: provider, Status: code}
	default:
		return fmt.Errorf("%s: unexpected HTTP %d", provider, code)
	}
}
