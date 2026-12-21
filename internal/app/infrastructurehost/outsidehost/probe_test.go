package outsidehost_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/outsidehost"

	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestInfrastructureRoutingManualMigrationSkipsOwnerProbe(t *testing.T) {
	host := outsidehost.New("/absent-install/delegate-run", infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn})
	var unavailableReader *taskdir.ReadOnlyStore
	selected, err := host.Probe(t.Context(), unavailableReader)
	if err != nil || selected.ProbeErr != nil || selected.Owner != (infrastartup.StartupReference{}) {
		t.Fatalf("manual migration probed an owner: selected=%+v error=%v", selected, err)
	}
}
