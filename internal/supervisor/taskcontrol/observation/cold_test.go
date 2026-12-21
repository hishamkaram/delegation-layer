package observation

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/taskfixture"
	supervisortaskcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol"
	fixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func TestColdTaskObservationRefusesMissingGeneration(t *testing.T) {
	fixture := taskfixture.NewHelperAdmissionFixture(t)
	binding := fixturegeneration.GenerationBinding(fixture.Store.Root, "observation-data")
	// The absent saved files force canonical cold preparation to refuse. No CLI
	// is available in the explicitly empty lookup scope, so no actor can start.
	observed, observeErr := ObserveTaskSupervisorWithOptions(t.Context(), fixture.Store, binding, &taskmeta.MetaRecord{Environment: []string{}}, supervisortaskcontrol.TaskSupervisorObservationOptions{Control: pueue.Options{Environment: []string{}}, Lookup: installation.ExecutableLookup{Environment: []string{}}})
	if observed.Client != nil {
		t.Cleanup(func() {
			if closeErr := observed.Client.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
	}
	if observeErr == nil {
		t.Fatal("missing saved generation unexpectedly prepared")
	}
}
