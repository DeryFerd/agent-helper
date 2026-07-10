package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/bepitulaz/agent-helper/internal/clierr"
	"github.com/bepitulaz/agent-helper/internal/output"
	"github.com/bepitulaz/agent-helper/internal/search"
)

// Exit codes form a stable contract for calling agents.
const (
	ExitOK       = 0   // success (including zero results)
	ExitError    = 1   // runtime failure: network, all providers exhausted, bad JSON, timeout
	ExitUsage    = 2   // bad flags/args, empty query, unknown command
	ExitConfig   = 3   // no provider configured / missing key for a forced provider
	ExitCanceled = 130 // canceled via SIGINT (128 + SIGINT)
)

// ExitCodeFor maps an error returned by root.Execute to an exit code.
func ExitCodeFor(err error) int {
	if err == nil {
		return ExitOK
	}
	var ue *clierr.UsageError
	if errors.As(err, &ue) {
		return ExitUsage
	}
	var ce *clierr.ConfigError
	if errors.As(err, &ce) || errors.Is(err, search.ErrNoProvider) {
		return ExitConfig
	}
	if errors.Is(err, context.Canceled) {
		return ExitCanceled
	}
	// Cobra's native errors (unknown command/flag) are plain errors.
	msg := err.Error()
	if strings.HasPrefix(msg, "unknown command") ||
		strings.HasPrefix(msg, "unknown flag") ||
		strings.HasPrefix(msg, "unknown shorthand flag") {
		return ExitUsage
	}
	return ExitError
}

// Handle prints a single, secret-free diagnostic to stderr and returns the exit
// code. Results are never written here — only stderr.
func Handle(err error, stderr io.Writer) int {
	if err == nil {
		return ExitOK
	}
	switch {
	case errors.Is(err, context.Canceled):
		fmt.Fprintln(stderr, "error: canceled")
	case errors.Is(err, context.DeadlineExceeded):
		fmt.Fprintln(stderr, "error: request timed out")
	default:
		// Error text can quote upstream response bodies; sanitize so a
		// hostile upstream can't smuggle control sequences onto stderr.
		fmt.Fprintf(stderr, "error: %s\n", output.Line(err.Error()))
	}
	return ExitCodeFor(err)
}
