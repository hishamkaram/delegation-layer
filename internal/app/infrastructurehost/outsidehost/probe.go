package outsidehost

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/cleanupclaim"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"

	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Observation struct {
	Owner    infrastartup.StartupReference
	ProbeErr error
}

// Authenticated reuse does not depend on installation equality. Probe failures
// remain diagnostics unless they retain cleanup; election owns birth permission.
func (h Host) Probe(ctx context.Context, reader *taskdir.ReadOnlyStore) (selected Observation, resultErr error) {
	if h.initial.Kind == infrastartup.InitialMigrateOwn {
		return selected, nil
	}
	owner, probeErr := infraclient.ProbeOwner(ctx, reader)
	if probeErr == nil {
		selected.Owner = owner
		return selected, nil
	}
	if cleanupclaim.Retained(probeErr) {
		return selected, probeErr
	}
	selected.ProbeErr = probeErr
	return selected, nil
}
