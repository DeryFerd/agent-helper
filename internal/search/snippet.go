package search

import "strings"

// maxSnippetChars caps each result's snippet so output stays token-predictable
// for an agent. Providers occasionally return very long excerpts (Exa highlights
// can span thousands of characters, including whole code blocks); we keep just
// enough for relevance. The --full flag bypasses the cap.
const maxSnippetChars = 300

// applySnippetPolicy normalizes each result's snippet to a single line and,
// unless full is set, truncates it to maxSnippetChars. Presentation policy lives
// here rather than in providers, so both text and JSON output stay consistent.
func applySnippetPolicy(resp *Response, full bool) {
	for i := range resp.Results {
		s := strings.Join(strings.Fields(resp.Results[i].Snippet), " ") // collapse whitespace/newlines
		if !full {
			s = truncate(s, maxSnippetChars)
		}
		resp.Results[i].Snippet = s
	}
}

// truncate shortens s to at most max runes, breaking on a word boundary and
// appending an ellipsis when it actually truncates.
func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	cut := string(r[:max])
	if i := strings.LastIndexByte(cut, ' '); i > max/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " .,;:!?-–—") + " …"
}
