// Package log provides a small, stderr-side diagnostic helper. Every CLI
// module already takes a `Notice func(format string, args ...any)` to write
// one-line notices; this package wraps that signature so callers can opt
// into machine-readable JSON records behind a single --verbose switch.
//
// Callers own message content; this package owns formatting. A caller
// passes a level (e.g. "notice", "note"), a module label (e.g.
// "web_search"), and a bare message. The helper produces:
//
//   - Quiet (verbose=false): one line of "<level>: <msg>\n", written
//     to stderr. This is the existing contract every module relies on.
//   - Verbose (verbose=true): one JSON record per line, with fields
//     {ts, level, module, msg}, suitable for piping into `jq` or a
//     line-oriented log collector.
//
// A nil w is allowed in both modes: records are silently dropped. This
// keeps tests that pass nil from having to thread a /dev/null writer.
package log

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bepitulaz/agent-helper/internal/output"
)

// VerboseFlag is the name of the persistent --verbose flag the root
// cobra command registers. Subcommands look it up via
// cmd.Root().PersistentFlags().Lookup(VerboseFlag) so a typo cannot
// silently degrade a module to quiet output.
const VerboseFlag = "verbose"

// New returns a Notice that writes to w. The level is the prefix on
// the quiet line ("notice", "note", "warn", …) and the level field on
// the verbose JSON record. The module label is included in verbose
// records only; quiet output is byte-identical to the previous
// behavior for any caller that picks the same level it used to embed
// in its own prefix.
//
// A nil w is allowed: records are silently dropped. This keeps tests
// that pass nil from having to thread a /dev/null-style writer.
func New(level, module string, verbose bool, w io.Writer) func(string, ...any) {
	if w == nil {
		return func(string, ...any) {}
	}
	if !verbose {
		// Quiet path: "<level>: <msg>\n". Messages can embed remote
		// values (upstream error bodies, stop names), so the whole
		// message is forced onto one control-character-free line —
		// which also strips the trailing "\n" callers historically
		// passed.
		return func(format string, args ...any) {
			msg := output.Line(fmt.Sprintf(format, args...))
			fmt.Fprintf(w, "%s: %s\n", level, msg)
		}
	}
	// Verbose path: one JSON object per line. The encoder disables
	// HTML escaping so `&` and `<` in messages round-trip as-is
	// (matching the rest of the codebase, which uses
	// enc.SetEscapeHTML(false) for agent-facing output).
	return func(format string, args ...any) {
		msg := strings.TrimRight(fmt.Sprintf(format, args...), "\n")
		rec := struct {
			TS     string `json:"ts"`
			Level  string `json:"level"`
			Module string `json:"module"`
			Msg    string `json:"msg"`
		}{
			TS:     time.Now().UTC().Format(time.RFC3339Nano),
			Level:  level,
			Module: module,
			Msg:    msg,
		}
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(rec)
	}
}

// NoticeForCommand returns a Notice for cmd, honoring the root
// --verbose persistent flag. The module label is included in verbose
// records so a downstream collector can group them per command. When
// --verbose is unset the existing "<level>: <msg>\n" one-line format
// is preserved.
//
// The cobra Command's ErrOrStderr is used as the writer so notices
// stay off stdout (results go there) and off the agent's --json parse
// stream.
//
// If the root command has not registered the --verbose flag (Lookup
// returns nil), the helper defaults to quiet. This is a defensive
// fallback: in practice, cli.NewRootCommand always registers the
// flag, but it keeps tests that build a partial command tree from
// panicking.
func NoticeForCommand(cmd *cobra.Command, module, level string) func(string, ...any) {
	verbose := false
	if f := cmd.Root().PersistentFlags().Lookup(VerboseFlag); f != nil {
		verbose = f.Value.String() == "true"
	}
	return New(level, module, verbose, cmd.ErrOrStderr())
}
