package search

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const exaEndpoint = "https://api.exa.ai/search"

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
	Type       string      `json:"type"`
	NumResults int         `json:"numResults"`
	Contents   exaContents `json:"contents"`
}

type exaContents struct {
	Highlights bool `json:"highlights"`
}

type exaResponse struct {
	Results []struct {
		Title      string   `json:"title"`
		URL        string   `json:"url"`
		Highlights []string `json:"highlights"`
		Text       string   `json:"text"`
		Summary    string   `json:"summary"`
	} `json:"results"`
}

func (p *exaProvider) Search(ctx context.Context, q Query) (*Response, error) {
	if p.apiKey == "" {
		return nil, &QuotaError{Provider: p.Name(), Reason: "missing_api_key"}
	}

	body, err := json.Marshal(exaRequest{
		Query:      q.Terms,
		Type:       "auto",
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
	defer drainClose(resp.Body)

	if err := classifyStatus(p.Name(), resp); err != nil {
		return nil, err
	}

	var out exaResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&out); err != nil {
		return nil, fmt.Errorf("exa: decoding response: %w", err)
	}

	res := &Response{Query: q.Terms, Provider: p.Name()}
	for _, r := range out.Results {
		res.Results = append(res.Results, Result{
			Title:   strings.TrimSpace(r.Title),
			URL:     r.URL,
			Snippet: exaSnippet(r.Highlights, r.Summary, r.Text),
		})
	}
	return res, nil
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
