package quiescence_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	maintenancepolicy "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence"
	fixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	fixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	fixturestore "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/store"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	lifecyclefixturebudgetfixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/budgetfixture"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	locationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
)

func runtimeTestBinding(store *taskdir.Store) supervisorref.SupervisorRef {
	return fixturegeneration.ContinuationSupervisorRef(store.Root, taskdigest.ComputeSHA256([]byte("runtime-quiescence-fixture")), "unix:"+filepath.Join(store.Root, "runtime.sock"))
}

func TestRuntimeQuiescenceFindsRowlessTaskAndRetainsLiveOwner(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	lifecyclefixturebudgetfixture.PrepareAppBudgetRecords(t, td)
	recordMigrationClosure(t, td, lifetimerecord.LifetimeTerminationCompleted, true)
	binding := runtimeTestBinding(store)
	before := fixturestore.SnapshotStore(t, store.Root)
	if err := quiescence.CheckRuntimeQuiescence(t.Context(), store, binding, nil); err != nil {
		t.Fatalf("canonically closed rowless task blocked restart: %v", err)
	}
	if after := fixturestore.SnapshotStore(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("quiescence scan changed task history")
	}
	owner, err := td.TryAcquireLifetimeOwnerContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := owner.Release(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if err = quiescence.CheckRuntimeQuiescence(t.Context(), store, binding, nil); !errors.Is(err, maintenancepolicy.ErrRuntimeQuiescenceBusy) {
		t.Fatalf("live task owner returned %v", err)
	}
	if err = owner.Release(); err != nil {
		t.Fatal(err)
	}
	if err = quiescence.CheckRuntimeQuiescence(t.Context(), store, binding, nil); err != nil {
		t.Fatalf("released task owner stayed busy: %v", err)
	}
}

func TestRuntimeQuiescenceDoesNotUsePublicationAsClosure(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	outcome, cleanupErr, commitErr := td.PublishCandidateForTest("committed", "result.txt", []byte("answer\n"), predicateref.FixturePredicateRef())
	if err := errors.Join(cleanupErr, commitErr); err != nil || outcome == nil {
		t.Fatalf("publication fixture = (%+v, %v)", outcome, err)
	}
	err := quiescence.CheckRuntimeQuiescence(t.Context(), store, runtimeTestBinding(store), nil)
	if !errors.Is(err, maintenancepolicy.ErrRuntimeQuiescenceBusy) {
		t.Fatalf("terminal publication without closure returned %v", err)
	}
}

func TestFencedRuntimePreparationIsNeitherAdmissionNorClosure(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	binding := runtimeTestBinding(store)
	recordRuntimeUpgradeFence(t, store, binding)
	before := fixturestore.SnapshotStore(t, store.Root)
	if err := quiescence.CheckRuntimeQuiescence(t.Context(), store, binding, nil); !errors.Is(err, maintenancepolicy.ErrRuntimeQuiescenceBusy) {
		t.Fatalf("initial prepared task returned %v", err)
	}
	if err := quiescence.CheckMaintenanceQuiescence(t.Context(), store, binding, nil); err != nil {
		t.Fatalf("fenced preparation-only task returned %v", err)
	}
	if after := fixturestore.SnapshotStore(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("fenced observation fabricated task evidence or lock inodes")
	}
	observation, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
	if err != nil || observation.Proof != nil {
		t.Fatalf("preparation was promoted to closure = (%+v, %v)", observation, err)
	}
}

func TestRuntimeQuiescenceRefusesPartialCandidatesWithoutCreatingLocks(t *testing.T) {
	for _, family := range []string{"tasks", "inspections", "workspace-operations"} {
		t.Run(family, func(t *testing.T) {
			store := fixtureinspection.NewInspectionStore(t)
			path := filepath.Join(store.Root, family, strings.Repeat("8", 32))
			if err := os.MkdirAll(path, 0o700); err != nil {
				t.Fatal(err)
			}
			recordRuntimeUpgradeFence(t, store, runtimeTestBinding(store))
			before := fixturestore.SnapshotStore(t, store.Root)
			for _, check := range []func(context.Context, *taskdir.Store, supervisorref.SupervisorRef, []queuestatus.Job) error{quiescence.CheckRuntimeQuiescence, quiescence.CheckMaintenanceQuiescence} {
				if err := check(t.Context(), store, runtimeTestBinding(store), nil); err == nil {
					t.Fatal("partial rowless operation was ignored")
				}
			}
			if after := fixturestore.SnapshotStore(t, store.Root); !reflect.DeepEqual(before, after) {
				t.Fatal("partial observation repaired or created storage")
			}
		})
	}
}

func TestRuntimeQuiescenceQueueRowsCannotHideActiveOrAmbiguousWork(t *testing.T) {
	store := fixtureinspection.NewInspectionStore(t)
	binding := runtimeTestBinding(store)
	for _, state := range []queueprotocol.State{queueprotocol.StateUnknown, queueprotocol.StateQueued, queueprotocol.StateRunning, queueprotocol.StateStashed} {
		t.Run(string(state), func(t *testing.T) {
			err := quiescence.CheckRuntimeQuiescence(t.Context(), store, binding, []queuestatus.Job{{ID: 1, State: state}})
			if !errors.Is(err, maintenancepolicy.ErrRuntimeQuiescenceBusy) {
				t.Fatalf("unmanaged %s row returned %v", state, err)
			}
		})
	}
	label := "delegate:" + store.RootID + ":" + strings.Repeat("a", 32)
	for _, jobs := range [][]queuestatus.Job{
		{{ID: 1, State: queueprotocol.StateEnded, Label: &label}},
		{{ID: 1, State: queueprotocol.StateEnded}, {ID: 1, State: queueprotocol.StateEnded}},
		{{ID: 1, State: queueprotocol.State("future-state")}},
	} {
		if err := quiescence.CheckRuntimeQuiescence(t.Context(), store, binding, jobs); err == nil || errors.Is(err, maintenancepolicy.ErrRuntimeQuiescenceBusy) {
			t.Fatalf("ambiguous queue rows returned %v", err)
		}
	}
	if err := quiescence.CheckRuntimeQuiescence(t.Context(), store, binding, []queuestatus.Job{{ID: 1, State: queueprotocol.StateEnded}}); err != nil {
		t.Fatalf("unmanaged ended history row blocked empty runtime: %v", err)
	}
}

func TestRecoverableInspectionNonCandidatesRemainBusyWithoutSettlement(t *testing.T) {
	for _, kind := range []string{"intent-only", "registered-before-worker", "exact", "previous-boot-cooperative"} {
		t.Run(kind, func(t *testing.T) {
			store := runtimeRecoverableInspection(t, kind)
			before := fixturestore.SnapshotStore(t, store.Root)
			err := quiescence.CheckRuntimeQuiescence(t.Context(), store, runtimeTestBinding(store), nil)
			var fact *controlfact.ControlFactError
			if !maintenancepolicy.MaintenanceBusy(err) || !errors.Is(err, guardianclosure.ErrProofPending) || errors.As(err, &fact) {
				t.Logf("quiescence failure: root=%s error_type=%T deadline=%t canceled=%t identity=%t evidence=%t proof_pending=%t busy=%t", store.Root, err, errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled), errors.Is(err, taskfault.ErrIdentityMismatch), errors.Is(err, task.ErrEvidenceFault), errors.Is(err, guardianclosure.ErrProofPending), maintenancepolicy.MaintenanceBusy(err))
				if errors.As(err, &fact) {
					t.Logf("control fact: kind=%s name=%s reason=%s action=%s cause_type=%T", fact.FactKind, fact.Name, fact.ReasonCode, fact.NextAction, fact.Cause)
				}
				t.Fatalf("valid tracked inspection became a settlement refusal: %v", err)
			}
			if after := fixturestore.SnapshotStore(t, store.Root); !reflect.DeepEqual(before, after) {
				t.Fatal("passive recoverable inspection observation changed evidence")
			}
		})
	}
}

func runtimeRecoverableInspection(t *testing.T, kind string) *taskdir.Store {
	t.Helper()
	store, auxiliary := runtimeAuxiliaryFixture(t, "inspection", time.Now().Add(time.Minute))
	operation, ok := auxiliary.(*inspectionop.Operation)
	if !ok {
		t.Fatal("inspection fixture returned another operation family")
	}
	boot, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	scope, assurance := lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative
	if kind == "exact" {
		scope, assurance = lifetimerecord.LifetimeScopeCgroupV2, lifetimerecord.LifetimeAssuranceExact
	}
	if kind == "previous-boot-cooperative" {
		boot = runtimePreviousBoot(t, boot)
	}
	owner, err := operation.TryAcquireLifetimeOwner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	_, err = operation.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{ScopeKind: scope, Assurance: assurance, ScopePlan: "tracked-inspection", BootID: boot, Deadline: operation.Deadline()})
	if err != nil {
		t.Fatal(err)
	}
	if kind == "intent-only" {
		return store
	}
	// These saved facts test observation policy; no cgroup or process is created.
	_, err = operation.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{ScopeKind: scope, Assurance: assurance, ScopeID: "tracked-inspection", BootID: boot, Deadline: operation.Deadline()})
	if err != nil {
		t.Fatal(err)
	}
	if kind == "registered-before-worker" {
		return store
	}
	_, err = operation.RecordLifetimeWorkerContext(t.Context(), lifetimefacts.LifetimeWorkerFacts{PID: 1 << 30, ProcessStart: "tracked-worker", BootID: boot})
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func runtimePreviousBoot(t *testing.T, current string) string {
	t.Helper()
	separator := strings.LastIndex(current, ":")
	if separator >= 0 {
		for _, uuid := range []string{"00000000-0000-0000-0000-000000000000", "11111111-1111-1111-1111-111111111111"} {
			previous := current[:separator+1] + uuid
			if bootid.Compare(previous, current) == bootid.Different {
				return previous
			}
		}
	}
	t.Fatal("native boot identity cannot establish the previous-boot fixture")
	return ""
}

type runtimeAuxiliary interface {
	Close() error
	SealLifetimeUnlaunchedContext(context.Context) (*lifetimerecord.LifetimeUnlaunchedRecord, error)
	TryAcquireLifetimeOwner(context.Context) (*taskdir.LifetimeOwnerLease, error)
}

func runtimeAuxiliaryFixture(t *testing.T, family string, deadline time.Time) (*taskdir.Store, runtimeAuxiliary) {
	t.Helper()
	store := fixtureinspection.NewInspectionStore(t)
	binding := runtimeTestBinding(store)
	var operation runtimeAuxiliary
	var err error
	switch family {
	case "inspection":
		request := fixtureinspection.NewInspectionRequest(t, store)
		digest := taskdigest.ComputeSHA256([]byte("inspection-definition"))
		operation, err = inspectionop.OpenOperation(store, request, inspectioncontract.Binding{
			DefinitionRevision: "inspection-v1", DefinitionSHA256: digest,
			HelperExecutable: "/fixture/helper", HelperSHA256: digest,
			WorkerExecutable: "/fixture/worker", WorkerSHA256: digest,
			Supervisor: binding, RunnerOwnership: taskmeta.RunnerOwnershipManaged, WorkerExitProof: inspectioncontract.WorkerExitProofGuardianWaitV1,
		}, deadline.Add(-inspectioncontract.AdmissionTimeout))
	case "workspace":
		operation, err = workspaceoperation.OpenOperation(t.Context(), store, workspace.OperationRequest{
			SchemaVersion: task.SchemaVersion, RootID: store.RootID, OperationID: strings.Repeat("b", 32),
			Kind: workspace.OperationCheckpoint, Subject: usecontract.Subject{Kind: usecontract.SubjectTask, ID: strings.Repeat("c", 32), SHA256: taskdigest.ComputeSHA256([]byte("subject"))},
			Deadline: deadline.UTC().Format(time.RFC3339Nano), WorkerExecutable: "/fixture/worker", WorkerSHA256: taskdigest.ComputeSHA256([]byte("fixture-worker")), Supervisor: binding,
			Checkpoint: &workspace.CheckpointSelection{Kind: workspace.CheckpointOrdinary, Cwd: filepath.Join(store.Root, "project"), CwdIdentity: &locationcontract.DirectoryIdentity{Device: 1, Inode: 2}},
		})
	default:
		t.Fatalf("unknown auxiliary fixture %q", family)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return store, operation
}

func TestRuntimeQuiescenceIndependentlyScansAuxiliaryFamilies(t *testing.T) {
	for _, family := range []string{"inspection", "workspace"} {
		t.Run(family, func(t *testing.T) {
			store, operation := runtimeAuxiliaryFixture(t, family, time.Now().Add(-time.Minute))
			if _, err := operation.SealLifetimeUnlaunchedContext(t.Context()); err != nil {
				t.Fatal(err)
			}
			binding := runtimeTestBinding(store)
			before := fixturestore.SnapshotStore(t, store.Root)
			if err := quiescence.CheckRuntimeQuiescence(t.Context(), store, binding, nil); err != nil {
				t.Fatalf("rowless auxiliary closure blocked restart: %v", err)
			}
			if after := fixturestore.SnapshotStore(t, store.Root); !reflect.DeepEqual(before, after) {
				t.Fatal("auxiliary observation changed lifetime history")
			}
			owner, err := operation.TryAcquireLifetimeOwner(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if closeErr := owner.Release(); closeErr != nil {
					t.Error(closeErr)
				}
			}()
			if err = quiescence.CheckRuntimeQuiescence(t.Context(), store, binding, nil); !errors.Is(err, maintenancepolicy.ErrRuntimeQuiescenceBusy) {
				t.Fatalf("owned auxiliary lifetime returned %v", err)
			}
		})
	}
}

// everyDirectoryBarrierFault fails every directory barrier.
type everyDirectoryBarrierFault struct {
	faultfixture.BaseFaultInjector
}

func (*everyDirectoryBarrierFault) OnDirBarrier(string) error {
	return errors.New("injected directory barrier failure")
}

// The quiescence check lets its caller replace the root context, so it accepts
// an auxiliary closure only after proving the closure's records durable.
func TestRuntimeQuiescenceProvesAuxiliaryClosuresItAccepts(t *testing.T) {
	for _, family := range []string{"inspection", "workspace"} {
		t.Run(family, func(t *testing.T) {
			store, operation := runtimeAuxiliaryFixture(t, family, time.Now().Add(-time.Minute))
			if _, err := operation.SealLifetimeUnlaunchedContext(t.Context()); err != nil {
				t.Fatal(err)
			}
			binding := runtimeTestBinding(store)
			store.SetFaultInjector(&everyDirectoryBarrierFault{})
			err := quiescence.CheckRuntimeQuiescence(t.Context(), store, binding, nil)
			store.SetFaultInjector(nil)
			if !errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("quiescence over an unproven auxiliary closure = %v, want uncertain durability", err)
			}
			if err = quiescence.CheckRuntimeQuiescence(t.Context(), store, binding, nil); err != nil {
				t.Fatalf("quiescence after the proof succeeds = %v", err)
			}
		})
	}
}

func TestFencedRuntimeAuxiliaryPreparationDoesNotPublishClosure(t *testing.T) {
	for _, family := range []string{"inspection", "workspace"} {
		t.Run(family, func(t *testing.T) {
			store, _ := runtimeAuxiliaryFixture(t, family, time.Now().Add(time.Minute))
			binding := runtimeTestBinding(store)
			recordRuntimeUpgradeFence(t, store, binding)
			before := fixturestore.SnapshotStore(t, store.Root)
			if err := quiescence.CheckRuntimeQuiescence(t.Context(), store, binding, nil); !errors.Is(err, maintenancepolicy.ErrRuntimeQuiescenceBusy) {
				t.Fatalf("initial auxiliary preparation returned %v", err)
			}
			err := quiescence.CheckMaintenanceQuiescence(t.Context(), store, binding, nil)
			if family == "inspection" {
				var pending *maintenancepolicy.MaintenanceError
				if !errors.As(err, &pending) || pending.Assessment.FirstBlocker == nil || pending.Assessment.FirstBlocker.ReasonCode != "awaiting_deadline" {
					t.Fatalf("unexpired inspection did not retain its exact deadline blocker: %v", err)
				}
			} else if err != nil {
				t.Fatalf("fenced workspace preparation returned %v", err)
			}
			if after := fixturestore.SnapshotStore(t, store.Root); !reflect.DeepEqual(before, after) {
				t.Fatal("fenced auxiliary observation created a closure or owner inode")
			}
		})
	}
}

// The fixture writes the public durable variant, then the production reader
// validates it. It does not bypass the maintenance subject check.
func recordRuntimeUpgradeFence(t *testing.T, store *taskdir.Store, binding supervisorref.SupervisorRef) {
	t.Helper()
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(store.Root, ".supervisor")
	if err = os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(base, "bootstrap.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]any{"schema_version": task.SchemaVersion, "drain_v1": map[string]any{
		"root":        map[string]any{"path": pin.Root(), "id": pin.RootID(), "device": pin.Device(), "inode": pin.Inode()},
		"predecessor": binding, "operation_id": "upgrade-v1:" + strings.Repeat("9", 32), "mode": "operation_required", "phase": "draining",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(base, "bootstrap.pending"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMaintenancePreparationRequiresCanonicalMatchingFence(t *testing.T) {
	store, _, _ := lifecyclefixture.NewAppTestTask(t, false)
	binding := runtimeTestBinding(store)
	recordRuntimeUpgradeFence(t, store, binding)
	path := filepath.Join(store.Root, ".supervisor", "bootstrap.pending")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	before := fixturestore.SnapshotStore(t, store.Root)
	if err := quiescence.CheckMaintenanceQuiescence(t.Context(), store, binding, nil); !errors.Is(err, maintenancepolicy.ErrRuntimeQuiescenceBusy) {
		t.Fatalf("unfenced preparation admitted: %v", err)
	}
	if after := fixturestore.SnapshotStore(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("passive scan changed root")
	}
	recordRuntimeUpgradeFence(t, store, binding)
	other := binding
	other.ConfigDigest = taskdigest.ComputeSHA256([]byte("different predecessor"))
	if err := quiescence.CheckMaintenanceQuiescence(t.Context(), store, other, nil); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("mismatched predecessor accepted: %v", err)
	}
}
