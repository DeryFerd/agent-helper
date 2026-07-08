package search

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRenderText(t *testing.T) {
	var b strings.Builder
	resp := &Response{Query: "q", Provider: "exa", Results: []Result{{Title: "T", URL: "https://x", Snippet: "S"}}}
	if err := Render(&b, resp, false); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"Provider: exa", "1 result", "1. T", "https://x", "S"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestRenderTextEmpty(t *testing.T) {
	var b strings.Builder
	if err := Render(&b, &Response{Query: "nothing here"}, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "No results found") {
		t.Errorf("output = %q", b.String())
	}
}

func TestRenderJSONRoundTrip(t *testing.T) {
	var b strings.Builder
	resp := &Response{Query: "q", Provider: "exa", Results: []Result{{Title: "T", URL: "https://x?a=1&b=2", Snippet: "S"}}}
	if err := Render(&b, resp, true); err != nil {
		t.Fatal(err)
	}
	// SetEscapeHTML(false) keeps the ampersand literal. Had it been escaped, the
	// output would contain a=1&b=2 and this substring check would fail.
	if !strings.Contains(b.String(), "a=1&b=2") {
		t.Errorf("expected literal ampersand in URL, got escaped output:\n%s", b.String())
	}
	var back Response
	if err := json.Unmarshal([]byte(b.String()), &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.Provider != "exa" || len(back.Results) != 1 || back.Results[0].URL != "https://x?a=1&b=2" {
		t.Errorf("round-trip mismatch: %+v", back)
	}
}
