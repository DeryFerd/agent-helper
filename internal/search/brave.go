package search

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/bepitulaz/agent-helper/internal/httpx"
)

const braveEndpoint = "https://api.search.brave.com/res/v1/web/search"

// Environment variables owned by the Brave provider.
const (
	envBraveKey     = "BRAVE_API_KEY"  // fallback provider key
	envBraveBaseURL = "BRAVE_BASE_URL" // optional: override the Brave endpoint
)

// braveMaxCount is the API's per-request result cap.
const braveMaxCount = 20

// braveProvider is the fallback search backend.
type braveProvider struct {
	client  *http.Client
	apiKey  string
	baseURL string // overridable in tests
}

func newBraveProvider(client *http.Client, apiKey string) *braveProvider {
	return &braveProvider{client: client, apiKey: apiKey, baseURL: braveEndpoint}
}

func (p *braveProvider) Name() string { return "brave" }

type braveResponse struct {
	Web struct {
		Results []struct {
			Title       string `json:"title"`
			URL         string `json:"url"`
			Description string `json:"description"`
		} `json:"results"`
	} `json:"web"`
}

func (p *braveProvider) Search(ctx context.Context, q Query) (*Response, error) {
	if p.apiKey == "" {
		return nil, &QuotaError{Provider: p.Name(), Reason: "missing_api_key"}
	}

	count := q.Count
	if count > braveMaxCount {
		count = braveMaxCount
	}
	if count < 1 {
		count = 1
	}

	u, err := url.Parse(p.baseURL)
	if err != nil {
		return nil, fmt.Errorf("brave: bad endpoint: %w", err)
	}
	params := url.Values{}
	params.Set("q", q.Terms)
	params.Set("count", strconv.Itoa(count))
	u.RawQuery = params.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("brave: building request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Subscription-Token", p.apiKey)

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("brave: request failed: %w", err)
	}
	defer httpx.DrainClose(resp.Body)

	if err := classifyStatus(p.Name(), resp); err != nil {
		return nil, err
	}

	var out braveResponse
	if err := httpx.DecodeJSON(resp.Body, &out); err != nil {
		return nil, fmt.Errorf("brave: decoding response: %w", err)
	}

	res := &Response{Query: q.Terms, Provider: p.Name()}
	
	// Parse rate limit headers if present
	if remaining := resp.Header.Get("X-RateLimit-Remaining"); remaining != "" {
		if n, err := strconv.Atoi(remaining); err == nil {
			res.RateLimitRemaining = &n
		}
	}
	if reset := resp.Header.Get("X-RateLimit-Reset"); reset != "" {
		res.RateLimitResetHeader = reset
	} else if retryAfter := resp.Header.Get("Retry-After"); retryAfter != "" {
		res.RateLimitResetHeader = retryAfter
	}
	
	for _, r := range out.Web.Results {
		res.Results = append(res.Results, Result{
			Title:   cleanBraveText(r.Title),
			URL:     r.URL,
			Snippet: cleanBraveText(r.Description),
		})
	}
	return res, nil
}

// braveTagStripper removes the <strong> emphasis Brave wraps around matched
// terms so agent-facing output is plain text.
var braveTagStripper = strings.NewReplacer("<strong>", "", "</strong>", "")

func cleanBraveText(s string) string {
	return strings.TrimSpace(html.UnescapeString(braveTagStripper.Replace(s)))
}
