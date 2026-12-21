package cleanup

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	supervisorrowfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/rowfixture"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// refuseWorkerObservationAck fails the acknowledgement of the linked worker
// observation and no other barrier.
type refuseWorkerObservationAck struct {
	faultfixture.BaseFaultInjector
	hits int
}

func (f *refuseWorkerObservationAck) OnPostLinkDirBarrier(path string) error {
	if filepath.Base(path) != "worker-observation.json" {
		return nil
	}
	f.hits++
	return errors.New("injected worker observation acknowledgement failure")
}

// A legacy worker exit whose observation could not be proven durable is a
// storage fault a retry repeats, not active migration work: the preparation
// reports uncertain durability without the busy migration sentinel.
func TestLegacyWorkerExitProofFailureIsNotMigrationBusy(t *testing.T) {
	fixture := supervisorrowfixture.NewCustodyCleanupFixture(t)
	job := fixture.UnpreparedInspection(t, "a", 7, inspectioncontract.Binding{})
	native := NewCleanup(nativeOnlyEvidence{evidence: &scriptedInspectionEvidence{}}, absentWorkspace)
	prepare := func() error {
		return native.PrepareEndedInspectionEvidence(t.Context(), fixture.Store, fixture.Legacy, strings.Repeat("a", 32), job)
	}
	fault := &refuseWorkerObservationAck{}
	fixture.Store.SetFaultInjector(fault)
	err := prepare()
	fixture.Store.SetFaultInjector(nil)
	if fault.hits != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, grouprecord.ErrGroupMigrationBusy) {
		t.Fatalf("worker exit over a failed proof = %v after %d acknowledgements; want uncertain durability and no busy migration", err, fault.hits)
	}
	if err = prepare(); err != nil {
		t.Fatalf("worker exit after the proof recovered = %v", err)
	}
}
