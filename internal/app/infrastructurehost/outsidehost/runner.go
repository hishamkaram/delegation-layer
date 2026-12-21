package outsidehost

import (
	"context"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/restartfence"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	installedrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Host owns an immutable selection snapshot for
// outside installed-runner selection. Only fixed application composition constructs
// it; it is not a Dependencies override. Task custom runners and RPC data do
// not select it.
type Host struct {
	defaultRunner string
	initial       infrastartup.InitialOperation
}

var _ infrastructure.EstablishmentHost = Host{}

func New(defaultRunner string, initial infrastartup.InitialOperation) Host {
	return Host{defaultRunner: defaultRunner, initial: initial}
}

func (h Host) PrepareOutsideRunner(ctx context.Context, target *taskdir.Store) (string, error) {
	if ctx == nil || target == nil {
		return "", os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := restartfence.Validate(ctx, target, h.initial); err != nil {
		return "", err
	}
	return installedrunner.ResolveRunner("", h.defaultRunner)
}
