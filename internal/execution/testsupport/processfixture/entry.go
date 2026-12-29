package processfixture

import (
	"os"
	"testing"

	guardianlaunchgate "github.com/hishamkaram/delegation-layer/internal/guardian/launchgate"
	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"
	"github.com/hishamkaram/delegation-layer/internal/testutil/raceenv"

	"golang.org/x/sys/unix"
)

func Main(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == guardianlaunchgate.LaunchGateMode {
		if err := guardianlaunchgate.RunLaunchGate(os.Args[2:], unix.Exec); err != nil {
			os.Exit(31)
		}
		os.Exit(0)
	}
	if code, handled := lifetime.RunProcessGroupPinMode(os.Args[1:]); handled {
		os.Exit(code)
	}
	raceenv.ShortenChildExits()
	os.Exit(goroutinecheck.Run(m))
}
