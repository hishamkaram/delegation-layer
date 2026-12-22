package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/interrupt"
	"github.com/hishamkaram/delegation-layer/internal/tui"
	"github.com/hishamkaram/delegation-layer/internal/tui/hangup"
)

// version is set at build time via -ldflags "-X main.version=...".
var version = "dev"

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "--npm-bootstrap" {
		return bootstrapNPM(args, stdout, stderr)
	}
	if len(args) >= 2 && args[0] == "upgrade" && args[1] == "--integration-documents" {
		return integrationDocuments(args, stdout)
	}
	if len(args) >= 2 && args[0] == "upgrade" && args[1] == "--session-host" {
		return boundHost(args, stdout, stderr)
	}
	if parsed, err := app.ParseArguments(args); err == nil {
		if routeErr := routeInstallation(parsed, args); routeErr != nil {
			if _, err := fmt.Fprintln(stderr, "Delegate startup paused.", diagnostic.Summary(routeErr, diagnostic.Selection)); err != nil {
				return 1
			}
			return 3
		}
		switch parsed.Command {
		case "tui":
			return tui.Launch(parsed, app.Dependencies{PublisherVersion: version, Input: os.Stdin}, os.Stdin, stdout, stderr)
		case "scheduler", "gateway", "tasks", "upgrade":
			ctx, stop := interrupt.Notify(context.Background())
			defer stop()
			return app.RunContext(ctx, args, stdout, stderr, app.Dependencies{PublisherVersion: version, Input: os.Stdin})
		}
	}
	return app.Run(args, stdout, stderr, app.Dependencies{PublisherVersion: version, Input: os.Stdin})
}

func main() {
	hangup.HoldHangupUntilExit(os.Args[1:])
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
