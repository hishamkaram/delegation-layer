package cleanup

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	supervisorrowfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/rowfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence"
	fixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	fixturestore "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/store"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func TestHistoricalRowlessInspectionPermitsMaintenanceWithoutDeletionAuthority(t *testing.T) {
	f := supervisorrowfixture.NewCustodyCleanupFixture(t)
	row := endedInspection(f, t, "a", 4, inspectioncontract.Binding{})
	binding := fixturegeneration.ContinuationSupervisorRef(f.Store.Root, taskdigest.ComputeSHA256([]byte("later generation")), "unix:"+filepath.Join(f.Store.Root, "runtime.sock"))
	before := fixturestore.SnapshotStore(t, f.Store.Root)
	// The old numeric ID can already belong to an unrelated ended history row.
	jobs := []queuestatus.Job{{ID: row.ID, State: queueprotocol.StateEnded}}
	if err := quiescence.CheckRuntimeQuiescence(t.Context(), f.Store, binding, jobs); err != nil {
		t.Fatalf("validated rowless historical inspection blocked later generation: %v", err)
	}
	policy := NewCleanup(&scriptedInspectionEvidence{invalid: map[string]bool{strings.Repeat("a", 32): true}}, absentWorkspace)
	if err := policy.InspectEndedJob(t.Context(), f.Store, f.Legacy, row); err != nil {
		t.Fatalf("historical migration eligibility depended on generic native validator: %v", err)
	}
	plan, err := policy.AuthorizeSuccessfulCleanup(t.Context(), f.Store.Root, f.Supervisor, []queuestatus.Job{row})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.RemoveIDs) != 0 {
		t.Fatalf("maintenance eligibility granted row deletion: %v", plan.RemoveIDs)
	}
	if !reflect.DeepEqual(before, fixturestore.SnapshotStore(t, f.Store.Root)) {
		t.Fatal("historical maintenance observation changed evidence")
	}
}
