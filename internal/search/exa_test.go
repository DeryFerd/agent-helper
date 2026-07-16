package search

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestExaProvider_Success(t *testing.T) {
	var gotBody exaRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if got := r.Header.Get("x-api-key"); got != "secret" {
			t.Errorf("x-api-key = %q, want secret", got)
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"title":"Go Context","url":"https://go.dev/blog/context","highlights":["ctx one","ctx two"]}]}`))
	}))
	defer srv.Close()

	p := newExaProvider(srv.Client(), "secret")
	p.baseURL = srv.URL

	resp, err := p.Search(context.Background(), Query{Terms: "golang context", Count: 5})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	// Request body must nest highlights under contents and carry type=auto.
	if gotBody.Type != "auto" || gotBody.NumResults != 5 || !gotBody.Contents.Highlights {
		t.Errorf("request = %+v, want type=auto numResults=5 contents.highlights=true", gotBody)
	}
	if gotBody.Query != "golang context" {
		t.Errorf("query = %q", gotBody.Query)
	}
	if len(resp.Results) != 1 {
		t.Fatalf("results = %d, want 1", len(resp.Results))
	}
	if got := resp.Results[0].Snippet; got != "ctx one … ctx two" {
		t.Errorf("snippet = %q, want joined highlights", got)
	}
	if resp.Provider != "exa" {
		t.Errorf("provider = %q, want exa", resp.Provider)
	}
}

func TestExaProvider_PeopleCategory(t *testing.T) {
	var gotBody exaRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"title":"Tony Kovanen","url":"https://linkedin.com/in/x","entities":[{"type":"person","properties":{"name":"Tony Kovanen","location":"Finland","workHistory":[{"title":"Founding Engineer","company":{"name":"Mastra"}}]}}]}]}`))
	}))
	defer srv.Close()

	p := newExaProvider(srv.Client(), "secret")
	p.baseURL = srv.URL
	resp, err := p.Search(context.Background(), Query{Terms: "co-founders of Vercel", Count: 2, Category: "people"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	// Vertical searches send category and omit type.
	if gotBody.Category != "people" {
		t.Errorf("category = %q, want people", gotBody.Category)
	}
	if gotBody.Type != "" {
		t.Errorf("type = %q, want omitted for vertical search", gotBody.Type)
	}
	if got := resp.Results[0].Snippet; got != "Founding Engineer at Mastra · Finland" {
		t.Errorf("person snippet = %q", got)
	}
}

func TestExaProvider_CompanyCategory(t *testing.T) {
	var gotBody exaRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"title":"Qdrant","url":"https://qdrant.tech/","entities":[{"type":"company","properties":{"name":"Qdrant","foundedYear":2021,"description":"Open-source vector search engine.","headquarters":{"city":"Berlin","country":"Germany"},"workforce":{"total":102}}}]}]}`))
	}))
	defer srv.Close()

	p := newExaProvider(srv.Client(), "secret")
	p.baseURL = srv.URL
	resp, err := p.Search(context.Background(), Query{Terms: "vector database startups", Count: 2, Category: "company"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if gotBody.Category != "company" {
		t.Errorf("category = %q, want company", gotBody.Category)
	}
	want := "Founded 2021 · Berlin, Germany · 102 employees — Open-source vector search engine."
	if got := resp.Results[0].Snippet; got != want {
		t.Errorf("company snippet = %q, want %q", got, want)
	}
}

func TestExaProvider_GeneralSendsTypeNoCategory(t *testing.T) {
	var gotBody exaRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer srv.Close()
	p := newExaProvider(srv.Client(), "secret")
	p.baseURL = srv.URL
	if _, err := p.Search(context.Background(), Query{Terms: "x", Count: 1}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if gotBody.Type != "auto" || gotBody.Category != "" {
		t.Errorf("general search body = %+v, want type=auto category empty", gotBody)
	}
}

func TestExaProvider_StatusMapping(t *testing.T) {
	cases := []struct {
		status    int
		wantQuota bool
		wantBad   bool
	}{
		{http.StatusPaymentRequired, true, false},
		{http.StatusTooManyRequests, true, false},
		{http.StatusUnauthorized, true, false},
		{http.StatusForbidden, true, false},
		{http.StatusBadRequest, false, true},
		{http.StatusUnprocessableEntity, false, true},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
		}))
		p := newExaProvider(srv.Client(), "secret")
		p.baseURL = srv.URL
		_, err := p.Search(context.Background(), Query{Terms: "x", Count: 1})
		srv.Close()

		var qe *QuotaError
		var be *badRequestError
		if tc.wantQuota && !errors.As(err, &qe) {
			t.Errorf("status %d: want QuotaError, got %v", tc.status, err)
		}
		if tc.wantBad && !errors.As(err, &be) {
			t.Errorf("status %d: want badRequestError, got %v", tc.status, err)
		}
	}
}

func TestExaProvider_MissingKey(t *testing.T) {
	p := newExaProvider(http.DefaultClient, "")
	_, err := p.Search(context.Background(), Query{Terms: "x", Count: 1})
	var qe *QuotaError
	if !errors.As(err, &qe) || qe.Reason != "missing_api_key" {
		t.Fatalf("want missing_api_key QuotaError, got %v", err)
	}
}

func TestExaProvider_ServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	p := newExaProvider(srv.Client(), "secret")
	p.baseURL = srv.URL
	_, err := p.Search(context.Background(), Query{Terms: "x", Count: 1})
	// 5xx is neither a QuotaError nor a badRequestError, but is fallback-worthy.
	var qe *QuotaError
	var be *badRequestError
	if errors.As(err, &qe) || errors.As(err, &be) {
		t.Errorf("500 mapped to typed error: %v", err)
	}
	if !shouldFallback(err) {
		t.Errorf("500 should be fallback-worthy: %v", err)
	}
}

func TestExaProvider_IncludesRateLimitHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-RateLimit-Remaining", "42")
		w.Header().Set("X-RateLimit-Reset", "1672531200")
		_, _ = w.Write([]byte(`{"results":[{"title":"Test","url":"https://example.com","highlights":["snippet"]}]}`))
	}))
	defer srv.Close()

	p := newExaProvider(srv.Client(), "secret")
	p.baseURL = srv.URL

	resp, err := p.Search(context.Background(), Query{Terms: "test", Count: 1})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if resp.RateLimitRemaining == nil {
		t.Fatal("RateLimitRemaining is nil, want 42")
	}
	if *resp.RateLimitRemaining != 42 {
		t.Errorf("RateLimitRemaining = %d, want 42", *resp.RateLimitRemaining)
	}
	if resp.RateLimitResetHeader != "1672531200" {
		t.Errorf("RateLimitResetHeader = %q, want 1672531200", resp.RateLimitResetHeader)
	}
}

func TestExaProvider_NoRateLimitHeadersOmitted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// No rate limit headers
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer srv.Close()

	p := newExaProvider(srv.Client(), "secret")
	p.baseURL = srv.URL

	resp, err := p.Search(context.Background(), Query{Terms: "test", Count: 1})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if resp.RateLimitRemaining != nil {
		t.Errorf("RateLimitRemaining = %v, want nil when header absent", resp.RateLimitRemaining)
	}
	if resp.RateLimitResetHeader != "" {
		t.Errorf("RateLimitResetHeader = %q, want empty when header absent", resp.RateLimitResetHeader)
	}
}

