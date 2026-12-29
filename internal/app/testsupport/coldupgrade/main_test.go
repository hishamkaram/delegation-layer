package coldupgrade

import (
	"os"
	"testing"

	isolatedcmd "github.com/hishamkaram/delegation-layer/internal/execution/isolated"
	"github.com/hishamkaram/delegation-layer/internal/testutil/raceenv"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"
)

func TestMain(m *testing.M) {
	if exit, handled := isolatedcmd.RunOwnerMode(os.Args[1:]); handled {
		os.Exit(exit)
	}
	if exit, handled := pueue.RunControlOwnerMode(os.Args[1:]); handled {
		os.Exit(exit)
	}
	raceenv.ShortenChildExits()
	os.Exit(goroutinecheck.Run(m))
}

func TestGoroutineLeakGuard(t *testing.T) { goroutinecheck.VerifyInstalled(t) }
