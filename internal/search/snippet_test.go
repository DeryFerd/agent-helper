package search

import (
	"strings"
	"testing"
)

func TestApplySnippetPolicy_TruncatesByDefault(t *testing.T) {
	long := strings.Repeat("word ", 400) // ~2000 chars
	resp := &Response{Results: []Result{{Snippet: long}}}
	applySnippetPolicy(resp, false)

	got := resp.Results[0].Snippet
	if !strings.HasSuffix(got, "…") {
		t.Errorf("expected ellipsis suffix, got %q", got)
	}
	if n := len([]rune(got)); n > maxSnippetChars+2 { // +2 for " …"
		t.Errorf("snippet too long: %d runes", n)
	}
}

func TestApplySnippetPolicy_FullKeepsLength(t *testing.T) {
	long := strings.Repeat("word ", 400)
	resp := &Response{Results: []Result{{Snippet: long}}}
	applySnippetPolicy(resp, true)

	got := resp.Results[0].Snippet
	if strings.HasSuffix(got, "…") {
		t.Errorf("full mode should not truncate: %q", got[len(got)-10:])
	}
	if len([]rune(got)) <= maxSnippetChars {
		t.Errorf("full snippet unexpectedly short: %d runes", len([]rune(got)))
	}
}

func TestApplySnippetPolicy_CollapsesWhitespace(t *testing.T) {
	resp := &Response{Results: []Result{{Snippet: "line one\n  line   two"}}}
	applySnippetPolicy(resp, true) // whitespace is normalized even in full mode
	if got := resp.Results[0].Snippet; got != "line one line two" {
		t.Errorf("whitespace not collapsed: %q", got)
	}
}
