package search

import (
	"fmt"
	"io"
	"strings"

	"github.com/bepitulaz/agent-helper/internal/output"
)

// Render writes the response to w as JSON (asJSON) or agent-readable text.
//
// When asJSON and safe are both true, every result's Title, URL, and Snippet
// are run through output.Text before encoding. This strips C0 control
// characters (including ESC, the introducer for ANSI escape sequences),
// DEL, and the C1 control range, which encoding/json would otherwise leave
// in the string verbatim. The opt-in design keeps --json byte-exact for
// existing callers (the agent's own prompt-injection caveat in AGENTS.md
// already says search-result strings are untrusted); the safe path is
// for agents that want the CLI to apply the same sanitization the text
// renderer already does.
func Render(w io.Writer, resp *Response, asJSON bool, safe bool) error {
	if asJSON {
		if safe {
			sanitizeForJSON(resp)
		}
		return output.JSON(w, resp)
	}
	return renderText(w, resp)
}

// sanitizeForJSON rewrites every result's remote-controlled strings so
// that C0 / DEL / C1 control characters are removed while printable
// content (including non-ASCII letters) is preserved. output.Text is
// reused rather than reinventing the rule, so any future tightening
// (e.g. new control ranges) applies here too.
func sanitizeForJSON(resp *Response) {
	for i := range resp.Results {
		r := &resp.Results[i]
		r.Title = output.Text(r.Title)
		r.URL = output.Text(r.URL)
		r.Snippet = output.Text(r.Snippet)
	}
}

func renderText(w io.Writer, resp *Response) error {
	if len(resp.Results) == 0 {
		_, err := fmt.Fprintf(w, "No results found for %q.\n", resp.Query)
		return err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Provider: %s — %d result%s for %q\n\n",
		resp.Provider, len(resp.Results), plural(len(resp.Results)), resp.Query)
	for i, r := range resp.Results {
		// Titles, URLs, and snippets are remote-controlled: force each onto a
		// single clean line so a hostile page can't forge extra result entries
		// or emit terminal escape sequences.
		title := output.Line(r.Title)
		if title == "" {
			title = "(untitled)"
		}
		fmt.Fprintf(&b, "%d. %s\n", i+1, title)
		fmt.Fprintf(&b, "   %s\n", output.Line(r.URL))
		if s := output.Line(r.Snippet); s != "" {
			fmt.Fprintf(&b, "   %s\n", s)
		}
		if i < len(resp.Results)-1 {
			b.WriteByte('\n')
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
