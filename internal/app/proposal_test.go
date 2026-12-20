package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/settlementcase"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"

	"github.com/hishamkaram/delegation-layer/internal/app/migrationtarget"
	statusfixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/supervisorfixture"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	upgradediagnostic "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/diagnostic"
	upgradeoutcome "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/outcome"

	maintenanceprojection "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/projection"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"

	"github.com/hishamkaram/delegation-layer/internal/app/queuecleanup"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
)

// This composes the real terminal preparer and CLI projection. Native acceptance
// separately exercises the resident RPC and an actually observed/Waited worker.
func TestInspectionPreparationPreservesSettlementThroughUpgradeProjection(t *testing.T) {
	f := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	op := inspectionSettlementOperation(t, f, time.Now(), true)
	recordInspectionSettlementLifetime(t, op)
	pin, err := f.store.PinRootContext(t.Context())
	settlementcase.Require(t, err)
	var operation upgradestate.PrivateUpgradeObservation
	err = pueue.WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		var beginErr error
		operation, beginErr = pueue.BeginPrivateUpgradeWithLock(ctx, pin, upgradestate.UpgradeOperationRequired, f.options)
		if beginErr != nil {
			return beginErr
		}
		return queuecleanup.PrepareTerminal(ctx, f.root, op.Request().Binding.Supervisor, nil)
	})
	var pending *supervisormaintenance.MaintenanceError
	if !supervisormaintenance.MaintenanceBusy(err) || !errors.As(err, &pending) || pending.Assessment.FirstBlocker == nil || pending.Assessment.FirstBlocker.ReasonCode != "inspection_closure_unproven" {
		t.Fatalf("terminal preparation replaced the supported settlement blocker: %v", err)
	}
	opID, parseErr := infraupgrade.ParseUpgradeOperationID(string(operation.OperationID))
	settlementcase.Require(t, parseErr)
	outcome := infraupgrade.UpgradeOutcome{
		Condition: infraupgrade.UpgradePending,
		Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed},
		Report:    infraupgrade.UpgradeReport{OperationID: opID, Mode: infraupgrade.UpgradeOperationRequired, Phase: infraupgrade.UpgradeDraining, Predecessor: operation.Predecessor},
	}
	result := commandOutcome(upgradeoutcome.Finish(commandinput.Values{}, supervisorview.New("ensure-owner"), outcome, nil))
	diagnostic := supervisorview.New("status")
	diagnostic.SupervisorControl.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	maintenanceprojection.ApplyAssessment(diagnostic.SupervisorControl, pending.Assessment)
	result.code, result.err = upgradediagnostic.ApplyDiagnostic(result.response.SupervisorControl, result.code, result.err, diagnostic.SupervisorControl, nil)
	control := result.response.SupervisorControl
	if result.code != 3 || result.err != nil || control.State != "blocked" || control.NextAction != "settle_inspection" || control.Upgrade == nil || control.Upgrade.OperationID != string(operation.OperationID) {
		t.Fatalf("upgrade lost its settlement guidance or operation: %+v error=%v", control, result.err)
	}
}

// proposalReadProof fails each store directory proof issued while the
// inspection proposal transaction runs, and no other proof.
type proposalReadProof struct {
	faultfixture.BaseFaultInjector
	hits int
}

func (f *proposalReadProof) OnDirBarrier(string) error {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		frame, more := frames.Next()
		if strings.HasSuffix(frame.Function, "/internal/inspection/group.groupMigrationSuccessors") {
			f.hits++
			return errors.New("injected proposal proof failure")
		}
		if !more {
			return nil
		}
	}
}

// Migration target selection acts on the inspection proposals, so it selects
// only over proven ones: with the proposal proof failing it reports uncertain
// durability and prepares nothing, and the explicit retry completes the
// recorded edge.
func TestInspectionMigrationSelectionProvesProposalsFirst(t *testing.T) {
	scenario := newHistoricalInspectionMigrationScenario(t)
	fixture := scenario.fixture
	prepareInterruptedInspectionMigration(t, scenario, false)
	status := `{"tasks":{},"groups":{"default":{"status":"Running","parallel_tasks":0},"delegation-inspection-` + fixture.store.RootID + `":{"status":"Running","parallel_tasks":1}}}`
	if err := os.WriteFile(fixture.statusPath, []byte(status), 0o600); err != nil {
		t.Fatal(err)
	}
	fault := &proposalReadProof{}
	fixture.store.SetFaultInjector(fault)
	err := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		options := componentfixture.PublicationOptions(t, fixture.root, fixture.component, fixture.options)
		client, prepareErr := migrationtarget.PrepareInspectionWithLock(ctx, fixture.store, scenario.legacyGroup, fixture.dependencies().supervisorLookup(), options)
		fixture.component.OwnClient(client, prepareErr)
		if client != nil {
			return errors.Join(errors.New("a target was prepared from unproven proposals"), prepareErr)
		}
		return prepareErr
	})
	fixture.store.SetFaultInjector(nil)
	var refusal *recoveryfault.PrivateRecoveryError
	if fault.hits == 0 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) || errors.As(err, &refusal) {
		t.Fatalf("selection over unproven proposals = %v after %d failed proposal proofs; want uncertain durability alone", err, fault.hits)
	}

	deps := withSupervisorProbeRouting(t, fixture.dependencies(), fixture.component)
	result := supervisorMigrate(fixture.root, deps, statusfixture.MigrationResponse())
	if result.code != 0 || result.err != nil {
		t.Fatalf("explicit retry after the proof recovered = %v", result.err)
	}
	complete, err := inspectiongroup.GroupMigrationComplete(t.Context(), fixture.store, scenario.legacyGroup, scenario.successorGroup)
	if err != nil || !complete {
		t.Fatalf("recorded inspection edge was not completed: %t %v", complete, err)
	}
}

// prepareOverProposals runs migration preparation under the bootstrap lock
// with fault installed for the proposal read. A prepared client fails the
// call, since every case here must prepare nothing.
func prepareOverProposals(t *testing.T, scenario *historicalInspectionMigrationScenario, fault taskdir.FaultInjector) error {
	t.Helper()
	fixture := scenario.fixture
	fixture.store.SetFaultInjector(fault)
	defer fixture.store.SetFaultInjector(nil)
	return pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		options := componentfixture.PublicationOptions(t, fixture.root, fixture.component, fixture.options)
		client, prepareErr := migrationtarget.PrepareInspectionWithLock(ctx, fixture.store, scenario.legacyGroup, fixture.dependencies().supervisorLookup(), options)
		fixture.component.OwnClient(client, prepareErr)
		if client != nil {
			return errors.Join(errors.New("a target was prepared over refused proposals"), prepareErr)
		}
		return prepareErr
	})
}

// A malformed proposal set is refused as an evidence fault only once the
// proposal records the refusal rests on are proven: with the proof failing the
// refusal is uncertain durability alone and changes no binding, and with a
// healthy proof it is the evidence fault.
func TestInspectionMigrationRefusesMalformedProposalsOnlyAfterTheirProof(t *testing.T) {
	t.Run("alternate without primary", func(t *testing.T) {
		requireProposalRefusalOnlyAfterItsProof(t, func(t *testing.T, _, primary string) {
			if err := os.Remove(primary); err != nil {
				t.Fatal(err)
			}
		})
	})
	t.Run("wrong proposal filename", func(t *testing.T) {
		requireProposalRefusalOnlyAfterItsProof(t, func(t *testing.T, alternate, _ string) {
			if err := os.Rename(alternate, filepath.Join(filepath.Dir(alternate), "migration-"+strings.Repeat("0", 32)+".json")); err != nil {
				t.Fatal(err)
			}
		})
	})
}

// requireProposalRefusalOnlyAfterItsProof malforms the interrupted
// migration's proposals through malform, which receives the alternate and
// primary proposal paths, then requires the refusal to wait for their proof.
func requireProposalRefusalOnlyAfterItsProof(t *testing.T, malform func(t *testing.T, alternate, primary string)) {
	t.Helper()
	scenario := newHistoricalInspectionMigrationScenario(t)
	fixture := scenario.fixture
	prepareInterruptedInspectionMigration(t, scenario, false)
	dir := filepath.Join(fixture.store.Root, "inspection-group")
	alternates, err := filepath.Glob(filepath.Join(dir, "migration-*.json"))
	if err != nil || len(alternates) != 1 {
		t.Fatalf("fixture alternate proposals = %v, %v; want exactly one", alternates, err)
	}
	malform(t, alternates[0], filepath.Join(dir, "migration.json"))
	binding, bound, err := bindingrecord.Read(fixture.root)
	if err != nil {
		t.Fatal(err)
	}

	fault := &proposalReadProof{}
	err = prepareOverProposals(t, scenario, fault)
	if fault.hits == 0 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("refusal over unproven proposals = %v after %d failed proposal proofs; want uncertain durability without an evidence fault", err, fault.hits)
	}
	after, stillBound, err := bindingrecord.Read(fixture.root)
	if err != nil || stillBound != bound || after != binding {
		t.Fatalf("binding after an unproven refusal = %+v %t %v; want %+v %t", after, stillBound, err, binding, bound)
	}

	err = prepareOverProposals(t, scenario, nil)
	if !prooferr.DecisionIs(err, task.ErrEvidenceFault) {
		t.Fatalf("refusal over proven malformed proposals = %v; want an evidence fault", err)
	}
}
