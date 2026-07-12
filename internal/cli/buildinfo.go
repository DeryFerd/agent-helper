package cli

// Build-time variables. Override with `-ldflags` at link time:
//
//	go build -ldflags "-X github.com/bepitulaz/agent-helper/internal/cli.Version=1.2.3 \
//	                   -X github.com/bepitulaz/agent-helper/internal/cli.Commit=$(git rev-parse --short HEAD) \
//	                   -X github.com/bepitulaz/agent-helper/internal/cli.Date=2026-07-12T10:00:00Z"
//
// The defaults are safe to read in tests (they form a parseable ISO timestamp
// for the JSON shape contract and a placeholder Go module path for the
// human-readable text). `go install` without -ldflags therefore reports a
// development build, which is the right signal.
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)
