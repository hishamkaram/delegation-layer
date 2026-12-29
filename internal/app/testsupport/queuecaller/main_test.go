package queuecaller_test

import (
	"io"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/runnerentry"
	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"
	"github.com/hishamkaram/delegation-layer/internal/testutil/raceenv"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func TestMain(m *testing.M) {
	runnerentry.Handle(os.Args[1:], func(args []string) int {
		return app.RunRunner(args, io.Discard, io.Discard, app.Dependencies{ResourceChecker: resourcecheck.Clear()})
	})
	raceenv.ShortenChildExits()
	os.Exit(goroutinecheck.Run(m))
}

func TestGoroutineLeakGuard(t *testing.T) { goroutinecheck.VerifyInstalled(t) }
