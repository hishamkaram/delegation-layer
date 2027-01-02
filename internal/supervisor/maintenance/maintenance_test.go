package maintenance

import (
	"context"
	"errors"
	"os"
	"testing"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"
)

func TestMaintenanceEvidenceFaultKeepsQueueOnlyActivity(t *testing.T) {
	for _, fixture := range []struct {
		name            string
		cause           error
		readiness, next string
	}{
		{"pending closure", TaskMaintenancePending("cccccccccccccccccccccccccccccccc", "lifetime_closure_unproven", errors.Join(grouprecord.ErrGroupMigrationBusy, guardianclosure.ErrProofPending)), "blocked", "human_review_task"},
		{"unreadable closure", os.ErrPermission, "unknown", "stop_and_report"},
		{"pending joined storage fault", errors.Join(TaskMaintenancePending("cccccccccccccccccccccccccccccccc", "lifetime_closure_unproven", grouprecord.ErrGroupMigrationBusy), os.ErrPermission), "unknown", "stop_and_report"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			got, err := classifyMaintenance([]maintenanceFact{{job: queuestatus.Job{ID: 7, State: queueprotocol.StateEnded}, taskID: "cccccccccccccccccccccccccccccccc", err: fixture.cause}})
			if got.ActiveWork != "none" || got.Readiness != fixture.readiness || got.FirstBlocker == nil || got.FirstBlocker.NextAction != fixture.next || !errors.Is(err, fixture.cause) {
				t.Fatalf("assessment=%+v err=%v", got, err)
			}
		})
	}
}

func TestMaintenanceCompleteScanDoesNotHideLaterFault(t *testing.T) {
	got, err := classifyMaintenance([]maintenanceFact{
		{job: queuestatus.Job{ID: 7, State: queueprotocol.StateRunning}},
		{job: queuestatus.Job{ID: 8, State: queueprotocol.StateEnded}, err: os.ErrPermission},
	})
	if got.Readiness != "unknown" || got.ActiveWork != "present" || got.FirstBlocker.ReasonCode != "evidence_unreadable" || !errors.Is(err, os.ErrPermission) || !errors.Is(err, pueue.ErrPrivateSupervisorMigrationBusy) {
		t.Fatalf("assessment=%+v err=%v", got, err)
	}
}

func TestMaintenanceUnknownQueueDoesNotClaimActivity(t *testing.T) {
	got, err := classifyMaintenance([]maintenanceFact{{job: queuestatus.Job{ID: 7, State: queueprotocol.StateUnknown}}})
	if got.Readiness != "unknown" || got.ActiveWork != "unknown" || got.FirstBlocker.ReasonCode != "queue_state_unknown" || !errors.Is(err, queueprotocol.ErrUnknown) {
		t.Fatalf("assessment=%+v err=%v", got, err)
	}
}

func TestMaintenanceInterruptedScanRetainsEarlierFault(t *testing.T) {
	got, err := interruptedMaintenance(context.Canceled, []maintenanceFact{{job: queuestatus.Job{ID: 7, State: queueprotocol.StateEnded}, err: os.ErrPermission}}, []queuestatus.Job{{ID: 7, State: queueprotocol.StateEnded}})
	if got.Readiness != "unknown" || got.ActiveWork != "none" || !errors.Is(err, os.ErrPermission) || !errors.Is(err, context.Canceled) {
		t.Fatalf("interruption lost fault: %+v %v", got, err)
	}
}

func TestMaintenanceOwnerContentionCannotHideHardFaults(t *testing.T) {
	for _, fault := range []error{nil, os.ErrPermission, os.ErrNotExist, taskfault.ErrIdentityMismatch, context.Canceled, context.DeadlineExceeded, &taskdir.LifetimeOwnerCleanupError{}} {
		cause := errors.Join(ErrRuntimeQuiescenceBusy, task.ErrLockBusy, fault)
		if busy := MaintenanceBusy(cause); busy != (fault == nil) {
			t.Fatalf("owner contention classification busy=%t with fault %v", busy, fault)
		}
	}
	if !MaintenanceBusy(task.ErrLockBusy) {
		t.Fatal("pure owner contention was not classified as busy")
	}
}

func TestSupervisorUnknownQueueStateIsNotObservedActivity(t *testing.T) {
	if got := QueueActivity(queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{{ID: 7, State: queueprotocol.StateUnknown}}}.Jobs); got != "unknown" {
		t.Fatalf("unknown queue state reported as observed activity: %q", got)
	}
}

// A refused entry is its own blocker with its own next step. It names no task
// or operation, and never stands for another fault beside it.
func TestRuntimeBlockerNamesARefusedEntry(t *testing.T) {
	refused := entryrefusal.Entry{RootID: "0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a", Folder: "workspaces", Kind: "workspace resource", Name: "odd"}.Unexpected(nil)
	want := MaintenanceBlocker{Kind: "root", Entry: "workspaces/odd", ReasonCode: entryrefusal.Unexpected, NextAction: "check_root"}
	if got := RuntimeMaintenanceBlocker(refused, false); *got != want {
		t.Fatalf("blocker = %+v, want %+v", *got, want)
	}
	general := MaintenanceBlocker{Kind: "observation", ReasonCode: "runtime_evidence_unreadable", NextAction: "stop_and_report"}
	if got := RuntimeMaintenanceBlocker(errors.Join(refused, os.ErrPermission), false); *got != general {
		t.Fatalf("blocker beside another fault = %+v, want %+v", *got, general)
	}
}
