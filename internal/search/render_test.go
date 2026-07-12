package search

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestRenderText(t *testing.T) {
	var b strings.Builder
	resp := &Response{Query: "q", Provider: "exa", Results: []Result{{Title: "T", URL: "https://x", Snippet: "S"}}}
	if err := Render(&b, resp, false, false); err != nil {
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
	if err := Render(&b, &Response{Query: "nothing here"}, false, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "No results found") {
		t.Errorf("output = %q", b.String())
	}
}

func TestRenderJSONRoundTrip(t *testing.T) {
	var b bytes.Buffer
	resp := &Response{Query: "q", Provider: "exa", Results: []Result{{Title: "T", URL: "https://x?a=1&b=2", Snippet: "S"}}}
	if err := Render(&b, resp, true, false); err != nil {
		t.Fatal(err)
	}
	// SetEscapeHTML(false) keeps the ampersand literal. Had it been escaped, the
	// output would contain a=1&b=2 and this substring check would fail.
	if !strings.Contains(b.String(), "a=1&b=2") {
		t.Errorf("expected literal ampersand in URL, got escaped output:\n%s", b.String())
	}
	var back Response
	if err := json.Unmarshal(b.Bytes(), &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.Provider != "exa" || len(back.Results) != 1 || back.Results[0].URL != "https://x?a=1&b=2" {
		t.Errorf("round-trip mismatch: %+v", back)
	}
}

// TestRenderJSONSafeStripsControlChars is the regression test for F-4.
// A title/URL/snippet containing ANSI escape sequences or C1 control
// characters (the kind a hostile upstream page can serve) must be
// sanitized in --json --safe output, mirroring the text-mode contract
// that output.Line already provides.
func TestRenderJSONSafeStripsControlChars(t *testing.T) {
	resp := &Response{
		Query:    "q",
		Provider: "exa",
		Results: []Result{
			{
				// Title with ANSI: a real Exa result could carry this.
				Title:   "Red \x1b[31mtitle\x1b[0m",
				URL:     "https://x",
				Snippet: "OK \u008bos\u009bc",
			},
		},
	}
	var b bytes.Buffer
	if err := Render(&b, resp, true, true /* safe */); err != nil {
		t.Fatalf("Render(safe=true): %v", err)
	}
	out := b.String()
	// None of the original control bytes should survive.
	for _, c := range []string{"\x1b", "\x1b[31m", "\x1b[0m", "\u008b", "\u009b"} {
		if strings.Contains(out, c) {
			t.Errorf("output still contains %q after safe rendering:\n%s", c, out)
		}
	}
	// The readable content must still be there so the agent can use the result.
	for _, want := range []string{"Red", "title", "OK", "osc"} {
		if !strings.Contains(out, want) {
			t.Errorf("safe output dropped %q:\n%s", want, out)
		}
	}
	// And the JSON must still be parseable.
	var back Response
	if err := json.Unmarshal(b.Bytes(), &back); err != nil {
		t.Fatalf("safe output is not valid JSON: %v\n%s", err, out)
	}
	if len(back.Results) != 1 {
		t.Errorf("round-trip lost the result")
	}
}

// TestRenderJSONDefaultDoesNotAlter guards backwards compatibility:
// --json without --safe must keep the current byte-exact behavior. The
// raw ESC byte (0x1b) is encoded by encoding/json as the escape sequence
// "\u001b" in valid JSON; the test checks for the bare ESC byte, which
// is impossible in valid JSON output, and for the un-escaped printable
// suffix "[31m" which would mean we stripped the control byte.
func TestRenderJSONDefaultDoesNotAlter(t *testing.T) {
	resp := &Response{
		Query:    "q",
		Provider: "exa",
		Results: []Result{{Title: "Red \x1b[31mX", URL: "https://x", Snippet: "S"}},
	}
	var b bytes.Buffer
	if err := Render(&b, resp, true, false /* safe */); err != nil {
		t.Fatalf("Render(safe=false): %v", err)
	}
	out := b.String()
	// The bare ESC byte cannot appear in valid JSON: encoding/json escapes
	// it as \u001b. If we ever sanitized on the default path, the bare
	// byte would still be absent — the right check is the absence of
	// the un-escaped "[31m" suffix.
	if !strings.Contains(out, "[31mX") {
		t.Errorf("default JSON mode altered the title; F-4 must be opt-in:\n%s", out)
	}
	// The title text should also still be present in its json-escaped form.
	if !strings.Contains(out, "Red \\u001b[31mX") {
		t.Errorf("default JSON mode lost the raw control byte (or sanitized it):\n%s", out)
	}
}
