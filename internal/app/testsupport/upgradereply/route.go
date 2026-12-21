package upgradereply

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentrouting"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Routing struct {
	*componentrouting.Route
	Outcome infraupgrade.UpgradeOutcome
	Cause   error
	calls   int
}

func (r *Routing) UpgradeOwn(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext, request infraupgrade.UpgradeRequest, _ bool) (infraupgrade.UpgradeOutcome, error) {
	if err := ctx.Err(); err != nil {
		return infraupgrade.UpgradeOutcome{}, err
	}
	if selected.Root != store.Root || selected.RootID != store.RootID || request.Action != infraupgrade.UpgradeEnsure {
		return infraupgrade.UpgradeOutcome{}, infraorigin.ErrIdentity
	}
	r.calls++
	return r.Outcome, r.Cause
}

func (r *Routing) Calls() int { return r.calls }
