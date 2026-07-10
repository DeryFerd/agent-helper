// Package output holds model-agnostic rendering helpers reusable by any module.
package output

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// Text returns s safe for multi-line terminal output: newlines and tabs are
// kept, every other control character (C0, DEL, C1) is removed. Remote strings
// pass through text renderers verbatim, so without this an upstream response
// could smuggle ANSI escape sequences into the terminal (or the transcript an
// agent parses). JSON output does not need it — encoding/json escapes control
// characters.
func Text(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r < 0x20 || r == 0x7F || (0x80 <= r && r <= 0x9F):
			return -1
		default:
			return r
		}
	}, s)
}

// Line returns s safe for single-line terminal output: control characters are
// dropped and all whitespace — including newlines, which would let a remote
// string forge extra lines in structured text output — collapses to single
// spaces.
func Line(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7F || (0x80 <= r && r <= 0x9F) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// JSON writes v as 2-space indented JSON followed by a newline. HTML escaping is
// disabled so URLs containing & and friends stay readable.
func JSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("encoding json: %w", err)
	}
	return nil
}
