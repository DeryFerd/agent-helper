package search

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBraveProvider_Success(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Subscription-Token"); got != "btok" {
			t.Errorf("token = %q, want btok", got)
		}
		if got := r.URL.Query().Get("q"); got != "open source llm" {
			t.Errorf("q = %q", got)
		}
		if got := r.URL.Query().Get("count"); got != "3" {
			t.Errorf("count = %q, want 3", got)
		}
		_, _ = w.Write([]byte(`{"web":{"results":[{"title":"LLM &amp; Co","url":"https://x.test","description":"An <strong>open</strong> model"}]}}`))
	}))
	defer srv.Close()

	p := newBraveProvider(srv.Client(), "btok")
	p.baseURL = srv.URL

	resp, err := p.Search(context.Background(), Query{Terms: "open source llm", Count: 3})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(resp.Results) != 1 {
		t.Fatalf("results = %d, want 1", len(resp.Results))
	}
	if got := resp.Results[0].Title; got != "LLM & Co" {
		t.Errorf("title = %q, want entity-unescaped", got)
	}
	if got := resp.Results[0].Snippet; got != "An open model" {
		t.Errorf("snippet = %q, want <strong> stripped", got)
	}
}

func TestBraveProvider_CountClamped(t *testing.T) {
	var gotCount string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCount = r.URL.Query().Get("count")
		_, _ = w.Write([]byte(`{"web":{"results":[]}}`))
	}))
	defer srv.Close()
	p := newBraveProvider(srv.Client(), "btok")
	p.baseURL = srv.URL
	if _, err := p.Search(context.Background(), Query{Terms: "x", Count: 100}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if gotCount != "20" {
		t.Errorf("count = %q, want clamped to 20", gotCount)
	}
}

func TestBraveProvider_MissingKey(t *testing.T) {
	p := newBraveProvider(http.DefaultClient, "")
	_, err := p.Search(context.Background(), Query{Terms: "x", Count: 1})
	if err == nil {
		t.Fatal("want error for missing key")
	}
}
