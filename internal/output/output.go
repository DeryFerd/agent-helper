// Package output holds model-agnostic rendering helpers reusable by any module.
package output

import (
	"encoding/json"
	"fmt"
	"io"
)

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
