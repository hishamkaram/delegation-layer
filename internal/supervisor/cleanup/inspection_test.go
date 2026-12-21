package cleanup

import (
	"errors"
	"strings"
	"testing"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	supervisorrowfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/rowfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// refuseInspectionProof fails and counts every directory and lock barrier of
// its store.
type refuseInspectionProof struct {
	faultfixture.BaseFaultInjector
	barriers int
}

func (f *refuseInspectionProof) refuse() error {
	f.barriers++
	return errors.New("injected inspection journal barrier failure")
}

func (f *refuseInspectionProof) OnDirBarrier(string) error           { return f.refuse() }
func (f *refuseInspectionProof) OnParentDirBarrier(string) error     { return f.refuse() }
func (f *refuseInspectionProof) OnPostLinkDirBarrier(string) error   { return f.refuse() }
func (f *refuseInspectionProof) OnLockFileBarrier(string) error      { return f.refuse() }
func (f *refuseInspectionProof) OnLockParentDirBarrier(string) error { return f.refuse() }
func (f *refuseInspectionProof) OnFlock(string, int) error           { return nil }

// The maintenance report describes an ended inspection through the real
// journal without a barrier, so it cannot fail on one. The transition scan
// of the same row acts on those records and has them proven first.
func TestEndedInspectionReportIssuesNoBarrierAndATransitionProves(t *testing.T) {
	fixture := supervisorrowfixture.NewCustodyCleanupFixture(t)
	taskID := strings.Repeat("a", 32)
	job := endedInspection(fixture, t, "a", 7, inspectioncontract.Binding{})
	cleanup := NewCleanup(nil, absentWorkspace)
	scan := func(recording scanread.Mode, fault *refuseInspectionProof) error {
		if fault != nil {
			fixture.Store.SetFaultInjector(fault)
			defer fixture.Store.SetFaultInjector(nil)
		}
		return cleanup.inspectEndedInspection(t.Context(), fixture.Store, fixture.Legacy, taskID, job, endedTaskClosedForMigration, recording, nil)
	}

	report := &refuseInspectionProof{}
	if err := scan(scanread.Observe, report); err != nil || report.barriers != 0 {
		t.Fatalf("report of an ended inspection = %v after %d barriers; want a description and no barrier", err, report.barriers)
	}
	// A failed proof is retried; it is no reason to migrate the supervisor.
	if err := scan(scanread.Record, &refuseInspectionProof{}); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, grouprecord.ErrGroupMigrationRequired) {
		t.Fatalf("transition scan over unproven inspection records = %v, want uncertain durability and no migration requirement", err)
	}
	if err := scan(scanread.Record, nil); err != nil {
		t.Fatalf("transition scan after the proof succeeds = %v", err)
	}
}
