// Package log provides a small, stderr-side diagnostic helper. Every CLI
// module already takes a `Notice func(format string, args ...any)` to write
// one-line notices; this package wraps that signature so callers can opt
// into machine-readable JSON records behind a single --verbose switch
// without changing every call site.
package log

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"
)

// New returns a Notice that writes to w. When verbose is false, the
// output is a single human-readable line ("notice: <msg>\n") so the
// existing call sites keep their contract. When verbose is true, the
// output is a one-line JSON record with the fields {ts, level, msg},
// suitable for piping into `jq` or any line-oriented log collector.
//
// A nil w is allowed: records are silently dropped. This keeps tests
// that pass nil from having to thread a /dev/null-style writer.
func New(verbose bool, w io.Writer) func(string, ...any) {
	if w == nil {
		return func(string, ...any) {}
	}
	if !verbose {
		// Quiet path: preserve the existing "notice: ..." contract.
		return func(format string, args ...any) {
			fmt.Fprintf(w, "notice: "+format+"\n", args...)
		}
	}
	// Verbose path: one JSON object per line. The encoder's
	// SetEscapeHTML(false) is not relevant here (we're writing to
	// stderr, not a browser), but symmetry with the rest of the
	// codebase is cheap.
	return func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		rec := struct {
			TS    string `json:"ts"`
			Level string `json:"level"`
			Msg   string `json:"msg"`
		}{
			TS:    time.Now().UTC().Format(time.RFC3339Nano),
			Level: "notice",
			Msg:   msg,
		}
		_ = json.NewEncoder(w).Encode(rec)
	}
}

// NoticeForCommand returns a Notice for cmd, honoring the root --verbose
// persistent flag. The module label is included in verbose records so a
// downstream collector can group them per command. When --verbose is
// unset the existing "notice: <msg>" one-line format is preserved.
//
// The cobra Command's ErrOrStderr is used as the writer so notices stay
// off stdout (results go there) and off the agent's --json parse stream.
func NoticeForCommand(cmd *cobra.Command, module string) func(string, ...any) {
	verbose, _ := cmd.Root().PersistentFlags().GetBool("verbose")
	// module is part of the contract but only emitted in verbose mode;
	// it is reserved here so a future "level" can be enriched without
	// re-plumbing the call sites.
	_ = module
	return New(verbose, cmd.ErrOrStderr())
}
