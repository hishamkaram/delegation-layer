package maintenancebatch

import (
	"context"
	"testing"

	admissionterminalfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

func Run(t *testing.T, ctx context.Context, supervisor *pueue.Client, launches, want int32) {
	t.Helper()
	if launches != want {
		t.Fatalf("maintenance launch requests=%d, want %d", launches, want)
	}
	if !supervisor.RunRequestedPrivateQueueMaintenance(ctx) {
		t.Fatal("persisted maintenance did not start")
	}
	admissionterminalfixture.WaitForPrivateQueueMaintenanceIdle(t, ctx, supervisor)
}
