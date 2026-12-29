package app

import (
	"io"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/runnerentry"
	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"
	"github.com/hishamkaram/delegation-layer/internal/testutil/raceenv"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func TestMain(m *testing.M) {
	if runVerificationProbe(os.Args[1:]) {
		os.Exit(1)
	}

	runnerentry.Handle(os.Args[1:], func(args []string) int {
		return RunRunner(args, io.Discard, io.Discard, Dependencies{ResourceChecker: resourcecheck.Clear()})
	})
	raceenv.ShortenChildExits()
	os.Exit(goroutinecheck.Run(m))
}

func TestGoroutineLeakGuard(t *testing.T) { goroutinecheck.VerifyInstalled(t) }
