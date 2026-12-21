package ownerrefresh

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/outsidehost"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/cleanupclaim"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Observe(ctx context.Context, reader *taskdir.ReadOnlyStore, currentRunner string, explicitRefresh bool) (outsidehost.Observation, Decision, error) {
	owner, probeErr := infraclient.ProbeOwner(ctx, reader)
	if probeErr != nil {
		if explicitRefresh || cleanupclaim.Retained(probeErr) {
			return outsidehost.Observation{}, Keep, probeErr
		}
		return outsidehost.Observation{ProbeErr: probeErr}, Keep, nil
	}
	required, err := Required(ctx, reader, owner, currentRunner, explicitRefresh)
	return outsidehost.Observation{Owner: owner}, required, err
}
