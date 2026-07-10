package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRedirectStripsKeysAcrossHosts verifies that a cross-host redirect does
// not forward the API-key headers: Go's own redirect logic only strips
// Authorization/Cookie-class headers, so the client must handle the custom
// ones itself. The two httptest servers listen on different ports, which
// counts as different hosts.
func TestRedirectStripsKeysAcrossHosts(t *testing.T) {
	var got http.Header
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
	}))
	defer target.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer origin.Close()

	req, err := http.NewRequest(http.MethodGet, origin.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("x-api-key", "sekret")
	req.Header.Set("X-Subscription-Token", "sekret2")
	req.Header.Set("Accept", "application/json")

	resp, err := New().Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	DrainClose(resp.Body)

	if got == nil {
		t.Fatal("redirect target was never reached")
	}
	if v := got.Get("x-api-key"); v != "" {
		t.Errorf("x-api-key forwarded across hosts: %q", v)
	}
	if v := got.Get("X-Subscription-Token"); v != "" {
		t.Errorf("X-Subscription-Token forwarded across hosts: %q", v)
	}
	if v := got.Get("Accept"); v != "application/json" {
		t.Errorf("benign header not forwarded: Accept = %q", v)
	}
}

// TestRedirectKeepsKeysSameHost verifies that same-host redirects (e.g. a
// path-level 302 within the API) still carry the key.
func TestRedirectKeepsKeysSameHost(t *testing.T) {
	var got http.Header
	mux := http.NewServeMux()
	mux.HandleFunc("/a", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/b", http.StatusFound)
	})
	mux.HandleFunc("/b", func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	req, err := http.NewRequest(http.MethodGet, srv.URL+"/a", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("x-api-key", "sekret")

	resp, err := New().Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	DrainClose(resp.Body)

	if got.Get("x-api-key") != "sekret" {
		t.Errorf("x-api-key lost on same-host redirect: %q", got.Get("x-api-key"))
	}
}

func TestValidateKeyedBaseURL(t *testing.T) {
	cases := []struct {
		raw    string
		wantOK bool
	}{
		{"", true},
		{"https://api.exa.ai", true},
		{"http://localhost:8080", true},
		{"http://127.0.0.1:9999/v1", true},
		{"http://api.exa.ai", false},
		{"http://evil.example", false},
		{"ftp://api.exa.ai", false},
		{"://bad", false},
	}
	for _, c := range cases {
		err := ValidateKeyedBaseURL("TEST_BASE_URL", c.raw)
		if ok := err == nil; ok != c.wantOK {
			t.Errorf("ValidateKeyedBaseURL(%q) error = %v, want ok=%v", c.raw, err, c.wantOK)
		}
	}
}

// TestReadAllRejectsOversizeBody verifies overflow is an error, not a silent
// truncation that would let a cut-off payload parse as complete data.
func TestReadAllRejectsOversizeBody(t *testing.T) {
	over := strings.NewReader(strings.Repeat("a", MaxResponseBytes+1))
	if _, err := ReadAll(over); err == nil {
		t.Fatal("oversize body should error")
	} else if _, ok := err.(*MaxResponseBytesError); !ok {
		t.Fatalf("error = %T, want *MaxResponseBytesError", err)
	}

	at := strings.NewReader(strings.Repeat("a", 4096))
	data, err := ReadAll(at)
	if err != nil || len(data) != 4096 {
		t.Fatalf("in-cap body: len=%d err=%v", len(data), err)
	}
}
