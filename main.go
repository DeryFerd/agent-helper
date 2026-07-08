// Command agent-helper is a modular CLI that AI agents invoke to accomplish
// tasks. The first module is web_search.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/bepitulaz/agent-helper/internal/cli"
)

func main() {
	// SIGINT/SIGTERM cancels in-flight requests instead of hanging.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	root := cli.NewRootCommand()
	err := root.ExecuteContext(ctx)
	os.Exit(cli.Handle(err, os.Stderr))
}
