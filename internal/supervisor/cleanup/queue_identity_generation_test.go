package cleanup

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/generationfixture"
	supervisorroutefixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/routefixture"
	supervisorrowfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/rowfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// A scan that removes, migrates or repairs a queue row on a predecessor
// generation match has that match proven; status and maintenance assessment
// read the same history without a barrier.
func TestMigrationSupervisorMatchIsProvenOnlyForAnActingScan(t *testing.T) {
	fixture, _ := supervisorroutefixture.NewWarmContinuationFixture(t)
	root := fixture.Store.Root
	restore := generationfixture.FailPrivateSupervisorBarrier(t, filepath.Dir(fixture.Target.ConfigPath))
	if matches, matchErr := scanread.FromControl(scanread.Observe.ControlReading()).MigrationMatches(root, fixture.Target, fixture.Legacy); matchErr != nil || !matches {
		t.Fatalf("report of a recorded predecessor = %t, %v; a report needs no barrier", matches, matchErr)
	}
	if matches, matchErr := scanread.FromControl(taskdir.ProveControlReads).MigrationMatches(root, fixture.Target, fixture.Legacy); !errors.Is(matchErr, prooferr.ErrUncertainDurability) || matches {
		t.Fatalf("acting workspace inspection accepted an unproven predecessor: matches=%t err=%v", matches, matchErr)
	}
	if matches, matchErr := scanread.Observe.MigrationMatches(root, fixture.Target, fixture.Legacy); matchErr != nil || !matches {
		t.Fatalf("observing scan of a recorded predecessor = %t, %v", matches, matchErr)
	}
	for _, recording := range []scanread.Mode{scanread.Prove, scanread.Record} {
		matches, matchErr := recording.MigrationMatches(root, fixture.Target, fixture.Legacy)
		if !errors.Is(matchErr, prooferr.ErrUncertainDurability) || matches {
			t.Fatalf("acting scan %d accepted an unproven predecessor: matches=%t err=%v", recording, matches, matchErr)
		}
		if matches, matchErr = recording.MigrationMatches(root, fixture.Target, fixture.Target); matchErr != nil || !matches {
			t.Fatalf("acting scan %d of the caller's own generation = %t, %v; it reads no record", recording, matches, matchErr)
		}
	}
	restore()
	if matches, matchErr := scanread.Prove.MigrationMatches(root, fixture.Target, fixture.Legacy); matchErr != nil || !matches {
		t.Fatalf("acting scan after the proof succeeds = %t, %v", matches, matchErr)
	}
}

// An ended-row validator that cannot prove the predecessor generation reports
// that storage cause. Discarding it for a receipt mismatch would tell the
// operator to migrate a row whose identity was never in doubt.
func TestEndedInspectionBindingReportsAnUnprovenGenerationAsItsCause(t *testing.T) {
	fixture, _ := supervisorroutefixture.NewWarmContinuationFixture(t)
	group := grouprecord.GroupRequestRecord{RootID: fixture.Store.RootID, Supervisor: fixture.Target, Name: (queueprotocol.InspectionIdentity{RootID: fixture.Store.RootID}).Group(), ParallelTasks: 1}
	rows := supervisorrowfixture.CustodyCleanupFixture{Store: fixture.Store, Supervisor: fixture.Legacy, Legacy: group}
	taskID := strings.Repeat("a", 32)
	job := rows.UnpreparedInspection(t, "a", 7, inspectioncontract.Binding{})
	operation, err := inspectionop.LoadOperationContext(t.Context(), fixture.Store, taskID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	restore := generationfixture.FailPrivateSupervisorBarrier(t, filepath.Dir(fixture.Target.ConfigPath))
	if err = validateEndedInspectionBinding(t.Context(), fixture.Store, group, operation, taskID, job, scanread.Observe); err != nil {
		t.Fatalf("report over a recorded predecessor = %v; a report needs no barrier", err)
	}
	err = validateEndedInspectionBinding(t.Context(), fixture.Store, group, operation, taskID, job, scanread.Prove)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, grouprecord.ErrGroupMigrationRequired) {
		t.Fatalf("acting validation over an unproven predecessor = %v; want uncertain durability, not a receipt mismatch", err)
	}
	restore()
	if err = validateEndedInspectionBinding(t.Context(), fixture.Store, group, operation, taskID, job, scanread.Prove); err != nil {
		t.Fatalf("acting validation after the proof succeeds = %v", err)
	}
}
