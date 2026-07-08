package agentrun

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestRenderText_StructuredAndCost(t *testing.T) {
	run := &Run{
		ID:     "run_1",
		Status: statusCompleted,
		Output: RunOutput{Structured: json.RawMessage(`{"companies":["Acme"]}`)},
	}
	run.CostDollars.Total = 0.0123

	var b bytes.Buffer
	if err := Render(&b, run, false); err != nil {
		t.Fatalf("Render: %v", err)
	}
	out := b.String()
	for _, want := range []string{"Run run_1 — completed", "Cost: $0.0123", `"companies"`} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	// Structured JSON should be pretty-printed (indented), not one line.
	if !strings.Contains(out, "\n  \"companies\"") {
		t.Errorf("structured body not indented:\n%s", out)
	}
}

func TestRenderText_FallsBackToTextThenPlaceholder(t *testing.T) {
	// No structured → use text.
	run := &Run{ID: "r", Status: statusCompleted, Output: RunOutput{Text: "just words"}}
	var b bytes.Buffer
	_ = Render(&b, run, false)
	if !strings.Contains(b.String(), "just words") {
		t.Errorf("want text body, got:\n%s", b.String())
	}

	// Neither structured nor text (structured is JSON null) → placeholder.
	run = &Run{ID: "r", Status: statusCompleted, Output: RunOutput{Structured: json.RawMessage(`null`)}}
	b.Reset()
	_ = Render(&b, run, false)
	if !strings.Contains(b.String(), "(no output)") {
		t.Errorf("want placeholder, got:\n%s", b.String())
	}
}

func TestRenderJSON_RoundTrips(t *testing.T) {
	run := &Run{ID: "r", Status: statusCompleted, Output: RunOutput{Structured: json.RawMessage(`{"k":1}`)}}
	run.CostDollars.Total = 0.5

	var b bytes.Buffer
	if err := Render(&b, run, true); err != nil {
		t.Fatalf("Render json: %v", err)
	}
	var got Run
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatalf("json invalid: %v\n%s", err, b.String())
	}
	if got.ID != "r" || got.CostDollars.Total != 0.5 {
		t.Errorf("round-trip mismatch: %+v", got)
	}
	// The indenting encoder re-indents the embedded structured JSON, so compare
	// semantically rather than byte-for-byte.
	var structured map[string]int
	if err := json.Unmarshal(got.Output.Structured, &structured); err != nil {
		t.Fatalf("structured not valid JSON: %v", err)
	}
	if structured["k"] != 1 {
		t.Errorf("structured = %s, want {\"k\":1}", got.Output.Structured)
	}
}
