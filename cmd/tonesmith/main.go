// Command tonesmith is the ToneSmith server and its operator commands.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/Toshik1978/tonesmith/internal/buildinfo"
	"github.com/Toshik1978/tonesmith/web"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)

	// The settings come from the environment of the process and from .env in the working directory.
	root := newRootCommand(buildinfo.Get(), web.Dist(), ".env")
	code := run(ctx, root, os.Args[1:], os.Stdout, os.Stderr)

	stop()
	os.Exit(code)
}
