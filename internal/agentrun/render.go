package agentrun

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/bepitulaz/agent-helper/internal/output"
)

// Render writes a completed run to w. With asJSON, it emits the full run object
// (id, status, output, usage, costDollars) for parsing. Otherwise it prints a
// compact header, the run cost, and the run's structured output (or text).
func Render(w io.Writer, run *Run, asJSON bool) error {
	if asJSON {
		return output.JSON(w, run)
	}
	return renderText(w, run)
}

func renderText(w io.Writer, run *Run) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Run %s — %s\n", output.Line(run.ID), output.Line(run.Status))
	fmt.Fprintf(&b, "Cost: $%.4f\n\n", run.CostDollars.Total)

	// The body is remote model output: keep its line structure but strip
	// terminal control sequences.
	body := output.Text(runBody(run))
	b.WriteString(body)
	if !strings.HasSuffix(body, "\n") {
		b.WriteByte('\n')
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// runBody prefers the schema-validated structured JSON, falling back to the free
// text, then to an explicit placeholder so empty output reads unambiguously.
func runBody(run *Run) string {
	if s := structuredText(run.Output.Structured); s != "" {
		return s
	}
	if t := strings.TrimSpace(run.Output.Text); t != "" {
		return t
	}
	return "(no output)"
}

// structuredText pretty-prints the structured JSON, treating absent/null as empty.
func structuredText(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		return trimmed // not valid JSON somehow — surface it verbatim
	}
	return buf.String()
}
