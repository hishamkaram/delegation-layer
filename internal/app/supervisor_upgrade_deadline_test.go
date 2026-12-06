package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	supervisorfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// maintenanceLeaseStall holds the maintenance lease acquisition until the
// observation has ended, so the scan itself is the interrupted step.
type maintenanceLeaseStall struct {
	taskdir.BaseFaultInjector
	release <-chan struct{}
}

func (*maintenanceLeaseStall) OnLockFileBarrier(string) error      { return nil }
func (*maintenanceLeaseStall) OnLockParentDirBarrier(string) error { return nil }
func (s *maintenanceLeaseStall) OnFlock(path string, operation int) error {
	if strings.HasSuffix(path, ".maintenance.lock") && operation&unix.LOCK_UN == 0 {
		<-s.release
	}
	return nil
}

func drainingStatusUnderInterruption(t *testing.T, interrupt func(context.Context) (context.Context, context.CancelFunc)) commandResult {
	t.Helper()
	fixture := prepareHistoricalObservationPhase(t, pueue.StateRunning)
	supervisorfixture.WriteUpgradeDrain(t, fixture.store, fixture.predecessor)
	deps := fixture.dependencies()
	store, err := taskdir.OpenExistingStoreMetadataContext(t.Context(), fixture.root, deps.storeDependencies().registry())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	observed, found, err := observeActiveSupervisorUpgrade(t.Context(), store)
	if err != nil || !found || observed.Phase != pueue.UpgradeDraining {
		t.Fatalf("draining fixture = %+v found=%t err=%v", observed, found, err)
	}
	ctx, cancel := interrupt(t.Context())
	defer cancel()
	store.SetFaultInjector(&maintenanceLeaseStall{release: ctx.Done()})
	return supervisorUpgradeStatus(ctx, store, deps, supervisorControlOptions(deps), newSupervisorCommandResponse("status"), observed)
}

// A draining status whose own maintenance scan runs out of time blames no
// task and hands the retained operation to its owner; the failed retained
// diagnostic keeps that deadline guidance. Cancellation stops.
func TestDrainingStatusMaintenanceInterruptionGuidance(t *testing.T) {
	for _, fixture := range []struct {
		name      string
		interrupt func(context.Context) (context.Context, context.CancelFunc)
		reason    string
		next      string
	}{
		{"deadline", func(parent context.Context) (context.Context, context.CancelFunc) {
			return context.WithTimeout(parent, 300*time.Millisecond)
		}, supervisor.MaintenanceDeadlineReason, "run_supervisor_ensure_owner"},
		{"cancellation", func(parent context.Context) (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(parent)
			time.AfterFunc(300*time.Millisecond, cancel)
			return ctx, cancel
		}, supervisor.MaintenanceCanceledReason, "stop_and_report"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			result := drainingStatusUnderInterruption(t, fixture.interrupt)
			control := result.response.SupervisorControl
			if result.code != 1 || result.err == nil || control.ReasonCode != fixture.reason || control.NextAction != fixture.next {
				t.Fatalf("code=%d reason=%q next=%q err=%v", result.code, control.ReasonCode, control.NextAction, result.err)
			}
			if control.FirstBlocker == nil || control.FirstBlocker.Kind != "observation" || control.FirstBlocker.TaskID != "" || control.FirstBlocker.ReasonCode != fixture.reason {
				t.Fatalf("interruption blamed a resource: %+v", control.FirstBlocker)
			}
			if control.Upgrade == nil || control.Upgrade.Diagnostic == nil {
				t.Fatal("retained upgrade diagnostic was not attempted")
			}
		})
	}
}

// A verified maintenance-deadline timeout skips the second full diagnostic
// scan and asks for the same request again; any other timeout keeps both the
// diagnostic and stop_and_report.
func TestEnsureOwnerMaintenanceDeadlineSkipsRepeatedDiagnostic(t *testing.T) {
	fixture := prepareHistoricalObservationPhase(t, pueue.StateRunning)
	for _, scenario := range []struct {
		reason     string
		next       string
		diagnostic bool
	}{
		{supervisor.MaintenanceDeadlineReason, "repeat_supervisor_ensure_owner", false},
		{"", "stop_and_report", true},
	} {
		routing := &supervisorUpgradeReplyRouting{
			componentPreparationRouting: componentPreparationRouting{test: t, owner: fixture.component, client: fixture.clientB, options: fixture.options},
			outcome: infrastructure.UpgradeOutcome{Condition: infrastructure.UpgradeTimeout, ReasonCode: scenario.reason, Preflight: infrastructure.UpgradePreflight{State: infrastructure.UpgradePreflightPassed}, Report: infrastructure.UpgradeReport{
				OperationID: infrastructure.UpgradeOperationID("upgrade-v1:" + strings.Repeat("a", 32)), Mode: infrastructure.UpgradeReactive, Phase: infrastructure.UpgradeDraining, Predecessor: fixture.predecessor,
			}},
		}
		deps := fixture.dependencies()
		deps.ownerRouting = routing
		result := supervisorEnsureOwner(Arguments{Root: fixture.root}, deps)
		control := result.response.SupervisorControl
		if routing.calls != 1 || result.code != 1 || control.NextAction != scenario.next || (control.DiagnosticSnapshotAt != "") != scenario.diagnostic {
			t.Fatalf("reason %q: calls=%d code=%d control=%+v", scenario.reason, routing.calls, result.code, control)
		}
	}
}
