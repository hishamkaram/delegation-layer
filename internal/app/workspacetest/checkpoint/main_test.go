package checkpoint_test

import (
	"os"
	"testing"

	launchgate "github.com/hishamkaram/delegation-layer/internal/app/launchgate"
	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"
	"github.com/hishamkaram/delegation-layer/internal/testutil/raceenv"
)

func TestMain(m *testing.M) {
	if exit, handled := launchgate.RunMode(os.Args[1:], os.Stderr); handled {
		os.Exit(exit)
	}
	raceenv.ShortenChildExits()
	os.Exit(goroutinecheck.Run(m))
}

func TestGoroutineLeakGuard(t *testing.T) { goroutinecheck.VerifyInstalled(t) }
