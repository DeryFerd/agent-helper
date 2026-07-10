package search

import (
	"fmt"
	"io"
	"strings"

	"github.com/bepitulaz/agent-helper/internal/output"
)

// Render writes the response to w as JSON (asJSON) or agent-readable text.
func Render(w io.Writer, resp *Response, asJSON bool) error {
	if asJSON {
		return output.JSON(w, resp)
	}
	return renderText(w, resp)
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
