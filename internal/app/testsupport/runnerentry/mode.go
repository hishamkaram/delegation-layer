package runnerentry

import (
	"os"

	"github.com/hishamkaram/delegation-layer/internal/app/launchgate"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/descriptorprobe"
	isolatedcmd "github.com/hishamkaram/delegation-layer/internal/execution/isolated"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

// Handle routes the actual owner subprocess modes shared by the app and
// queue handoff test binaries. The caller binds its compiled app runner.
func Handle(args []string, runQueue func([]string) int) {
	if exit, handled := isolatedcmd.RunOwnerMode(args); handled {
		os.Exit(exit)
	}
	if exit, handled := pueue.RunControlOwnerMode(args); handled {
		os.Exit(exit)
	}
	if exit, handled := launchgate.RunMode(args, os.Stderr); handled {
		os.Exit(exit)
	}
	if len(args) > 0 && args[0] == "--queue-maintenance" {
		if err := descriptorprobe.Record(args); err != nil {
			os.Exit(2)
		}
		os.Exit(runQueue(args))
	}
}
