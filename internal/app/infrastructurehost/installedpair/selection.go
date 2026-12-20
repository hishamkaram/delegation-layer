package installedpair

import (
	"context"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Equality is only the ordinary installation selection rule. It does not prove
// executable bytes unchanged. Reloading a same-path daemon requires the
// explicit proactive operation; an existing Drain always takes precedence.
func Ordinary(ctx context.Context, pin taskdir.RootPin, request infraupgrade.UpgradeRequest, selected infralaunch.LaunchContext) (bool, error) {
	if request.Action != infraupgrade.UpgradeEnsure {
		return false, nil
	}
	_, pending, err := upgradeview.Observe(ctx, pin, "")
	if err != nil || pending {
		return false, err
	}
	binding, found, err := bindingrecord.Read(pin.Root())
	if err != nil || !found {
		return false, prooferr.Classify(pueue.ErrPrivateSupervisorNotInitialized, err)
	}
	return binding.ClientExecutable == selected.SupervisorExecutable && binding.DaemonExecutable == filepath.Join(filepath.Dir(selected.SupervisorExecutable), "pueued"), nil
}
