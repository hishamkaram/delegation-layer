package main

import (
	"context"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
)

func init() {
	handled, err := infrastructure.RunOwnerMode(context.Background(), os.Args[1:], app.RuntimeRestartOrphanFixtureHost())
	if handled {
		if err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
}
