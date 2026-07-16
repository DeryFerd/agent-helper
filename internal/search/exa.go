package search

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/bepitulaz/agent-helper/internal/httpx"
)

const exaEndpoint = "https://api.exa.ai/search"

// Environment variables owned by the Exa provider.
const (
	envExaKey     = "EXA_API_KEY"  // shared with the exa_agent_run module (both use Exa)
	envExaBaseURL = "EXA_BASE_URL" // optional: override the /search endpoint (proxy/self-host/testing)
)

// exaProvider is the primary search backend.
type exaProvider struct {
	client  *http.Client
	apiKey  string
	baseURL string // overridable in tests
}

func newExaProvider(client *http.Client, apiKey string) *exaProvider {
	return &exaProvider{client: client, apiKey: apiKey, baseURL: exaEndpoint}
}

func (p *exaProvider) Name() string { return "exa" }

// exaRequest mirrors the Exa /search body. Note that content options nest under
// "contents" — a top-level "highlights" is silently ignored by the API.
type exaRequest struct {
	Query      string      `json:"query"`
	Type       string      `json:"type,omitempty"`     // omitted for vertical (category) searches
	Category   string      `json:"category,omitempty"` // "" general, "people", or "company"
	NumResults int         `json:"numResults"`
	Contents   exaContents `json:"contents"`
}

type exaContents struct {
	Highlights bool `json:"highlights"`
}

type exaResponse struct {
	Results []exaResult `json:"results"`
}

type exaResult struct {
	Title      string      `json:"title"`
	URL        string      `json:"url"`
	Highlights []string    `json:"highlights"`
	Text       string      `json:"text"`
	Summary    string      `json:"summary"`
	Entities   []exaEntity `json:"entities"` // present for people/company verticals
}

// exaEntity captures the structured metadata Exa returns for the people and
// company verticals. Only the fields we surface are modeled.
type exaEntity struct {
	Type       string   `json:"type"` // "person" | "company"
	Properties exaProps `json:"properties"`
}

type exaProps struct {
	Name         string        `json:"name"`
	Location     string        `json:"location"`     // person
	WorkHistory  []exaWorkItem `json:"workHistory"`  // person (most recent first)
	FoundedYear  int           `json:"foundedYear"`  // company
	Description  string        `json:"description"`  // company
	Headquarters *exaHQ        `json:"headquarters"` // company
	Workforce    *exaWorkforce `json:"workforce"`    // company
}

type exaWorkItem struct {
	Title   string `json:"title"`
	Company struct {
		Name string `json:"name"`
	} `json:"company"`
}

type exaHQ struct {
	City    string `json:"city"`
	Country string `json:"country"`
}

type exaWorkforce struct {
	Total int `json:"total"`
}

func (p *exaProvider) Search(ctx context.Context, q Query) (*Response, error) {
	if p.apiKey == "" {
		return nil, &QuotaError{Provider: p.Name(), Reason: "missing_api_key"}
	}

	// The vertical (people/company) searches use Exa's own retrieval; "type" is
	// only meaningful for general web search.
	reqType := "auto"
	if q.Category != "" {
		reqType = ""
	}

	body, err := json.Marshal(exaRequest{
		Query:      q.Terms,
		Type:       reqType,
		Category:   q.Category,
		NumResults: q.Count,
		Contents:   exaContents{Highlights: true},
	})
	if err != nil {
		return nil, fmt.Errorf("exa: encoding request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("exa: building request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("x-api-key", p.apiKey)

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("exa: request failed: %w", err)
	}
	defer httpx.DrainClose(resp.Body)

	if err := classifyStatus(p.Name(), resp); err != nil {
		return nil, err
	}

	var out exaResponse
	if err := httpx.DecodeJSON(resp.Body, &out); err != nil {
		return nil, fmt.Errorf("exa: decoding response: %w", err)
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
	
	for _, r := range out.Results {
		res.Results = append(res.Results, Result{
			Title:   strings.TrimSpace(r.Title),
			URL:     r.URL,
			Snippet: exaResultSnippet(r),
		})
	}
	return res, nil
}

// exaResultSnippet builds a snippet, preferring structured entity data for the
// people/company verticals and falling back to highlights/summary/text.
func exaResultSnippet(r exaResult) string {
	if len(r.Entities) > 0 {
		switch e := r.Entities[0]; e.Type {
		case "person":
			if s := personSnippet(e.Properties); s != "" {
				return s
			}
		case "company":
			if s := companySnippet(e.Properties); s != "" {
				return s
			}
		}
	}
	return exaSnippet(r.Highlights, r.Summary, r.Text)
}

// exaSnippet prefers highlights (the requested content mode), then summary, then
// raw text — whichever the API returned.
func exaSnippet(highlights []string, summary, text string) string {
	if len(highlights) > 0 {
		return strings.TrimSpace(strings.Join(highlights, " … "))
	}
	if s := strings.TrimSpace(summary); s != "" {
		return s
	}
	return strings.TrimSpace(text)
}

func personSnippet(p exaProps) string {
	var parts []string
	if len(p.WorkHistory) > 0 {
		w := p.WorkHistory[0]
		role := strings.TrimSpace(w.Title)
		if name := strings.TrimSpace(w.Company.Name); name != "" {
			if role != "" {
				role += " at " + name
			} else {
				role = name
			}
		}
		if role != "" {
			parts = append(parts, role)
		}
	}
	if loc := strings.TrimSpace(p.Location); loc != "" {
		parts = append(parts, loc)
	}
	return strings.Join(parts, " · ")
}

func companySnippet(p exaProps) string {
	var meta []string
	if p.FoundedYear > 0 {
		meta = append(meta, "Founded "+strconv.Itoa(p.FoundedYear))
	}
	if p.Headquarters != nil {
		loc := strings.TrimSpace(p.Headquarters.City)
		if c := strings.TrimSpace(p.Headquarters.Country); c != "" {
			if loc != "" {
				loc += ", " + c
			} else {
				loc = c
			}
		}
		if loc != "" {
			meta = append(meta, loc)
		}
	}
	if p.Workforce != nil && p.Workforce.Total > 0 {
		meta = append(meta, strconv.Itoa(p.Workforce.Total)+" employees")
	}

	head := strings.Join(meta, " · ")
	desc := strings.TrimSpace(p.Description)
	switch {
	case head != "" && desc != "":
		return head + " — " + desc
	case head != "":
		return head
	default:
		return desc
	}
}
