package operation

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/nativefixture"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	settlementrecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/resultrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/controlpath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/settlementnative"
)

func TestHistoricalFailedWorkerValidatesPartialResult(t *testing.T) {
	for _, invalid := range []bool{false, true} {
		t.Run(map[bool]string{false: "valid-partial", true: "malformed-partial"}[invalid], func(t *testing.T) {
			_, op := opfixture.Open(t, OpenOperation, "")
			_, err := op.ClaimStart(time.Unix(101, 0))
			opfixture.Must(t, err)
			opfixture.Must(t, op.RecordReceipt(42))
			result, err := resultrecord.New(contract.ResultEligible, []byte(`{"eligible":true}`), op.digest, op.factsLimit())
			opfixture.Must(t, err)
			_, err = op.control.Put(recordname.Result, result)
			opfixture.Must(t, err)
			opfixture.Must(t, op.RecordWorkerExitContext(t.Context(), 42, false))
			if invalid {
				opfixture.Must(t, os.WriteFile(filepath.Join(op.store.Root, "inspections", op.request.IdentityID(), recordname.Result), []byte("{"), 0o600))
			}
			err = ObserveMaintenanceContext(t.Context(), op.store, op.request.IdentityID(), settlementrecord.MaintenanceQueue{}, nil, taskdir.ProveControlReads, func(observation MaintenanceObservation) error {
				if !observation.HistoricalExit {
					t.Fatal("valid failed partial result did not establish historical exit")
				}
				return nil
			})
			if invalid {
				if err == nil {
					t.Fatal("malformed result was ignored")
				}
			} else {
				opfixture.Must(t, err)
				if _, err = op.ReadProof(); err == nil {
					t.Fatal("failed worker gained admission proof")
				}
			}
		})
	}
}

func nativeMaintenanceFixture(t *testing.T) (*taskdir.Store, *Operation, taskdir.RootPin, settlementrecord.MaintenanceQueue) {
	t.Helper()
	return nativeMaintenanceFixtureFor(t, nil)
}

// nativeMaintenanceFixtureFor is nativeMaintenanceFixture with the request
// adjusted by configure before the journal opens.
func nativeMaintenanceFixtureFor(t *testing.T, configure func(*taskspec.TaskRecord)) (*taskdir.Store, *Operation, taskdir.RootPin, settlementrecord.MaintenanceQueue) {
	t.Helper()
	store, request, binding := opfixture.New(t)
	if configure != nil {
		configure(&request)
	}
	binding.WorkerExitProof = contract.WorkerExitProofGuardianWaitV1
	binding.RunnerOwnership = taskmeta.RunnerOwnershipManaged
	op, err := OpenOperation(store, request, binding, time.Now())
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })
	owner, err := op.AcquireLifetimeOwner(t.Context())
	opfixture.OwnLifetime(t, owner)
	opfixture.Must(t, err)
	facts := lifetimefixture.Facts(op.Deadline())
	lifetimefixture.Register(t, op, facts)
	_, err = op.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{PID: 1234, ProcessStart: "recorded-worker", BootID: facts.BootID})
	opfixture.Must(t, err)
	opfixture.Must(t, owner.Release())
	pin, err := store.PinRootContext(t.Context())
	opfixture.Must(t, err)
	return store, op, pin, settlementrecord.MaintenanceQueue{Label: op.request.Label, State: settlementrecord.MaintenanceQueueAbsent}
}

func TestInspectionSettlementMaintenanceOnlyAndIdempotent(t *testing.T) {
	store, op, pin, queue := nativeMaintenanceFixture(t)
	native := nativefixture.Observation{Boot: "inspection-boot"}
	before, err := os.ReadDir(filepath.Join(store.Root, "inspections", op.request.IdentityID()))
	opfixture.Must(t, err)
	_, challenge, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native)
	opfixture.Must(t, err)
	after, err := os.ReadDir(filepath.Join(store.Root, "inspections", op.request.IdentityID()))
	opfixture.Must(t, err)
	if len(before) != len(after) {
		t.Fatal("prepare wrote evidence")
	}
	winner, err := op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, native)
	opfixture.Must(t, err)
	readWinner, readErr := op.ReadMaintenanceDispositionContext(t.Context(), pin)
	opfixture.Must(t, readErr)
	if *readWinner != *winner {
		t.Fatal("immutable reader changed winner")
	}
	repeated, err := op.ConfirmMaintenanceDispositionContext(t.Context(), pin, settlementrecord.MaintenanceQueue{}, challenge, nil)
	opfixture.Must(t, err)
	if *winner != *repeated {
		t.Fatal("repeated confirmation changed winner")
	}
	opfixture.Must(t, ObserveMaintenanceContext(t.Context(), store, op.request.IdentityID(), queue, native, taskdir.ProveControlReads, func(observation MaintenanceObservation) error {
		if !observation.Permission || observation.Disposition == nil || observation.HistoricalExit {
			t.Fatal("settlement maintenance permission missing")
		}
		evidence, err := lifetimeread.LoadEvidence(t.Context(), observation.Lifetime.Records)
		if err != nil {
			return err
		}
		closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
		if err != nil {
			return err
		}
		if closure.Closed() {
			t.Fatal("settlement fabricated native closure")
		}
		return nil
	}))
}

func TestInspectionSettlementRefusesLiveOrChangedBoot(t *testing.T) {
	_, op, pin, queue := nativeMaintenanceFixture(t)
	for _, native := range []nativefixture.Observation{{Live: true, Boot: "inspection-boot"}, {Boot: "different-boot"}} {
		if _, _, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native); err == nil {
			t.Fatal("unsafe settlement accepted")
		}
	}
	_, challenge, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, nativefixture.Observation{Boot: "inspection-boot"})
	opfixture.Must(t, err)
	if _, err = op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, strings.Repeat("f", 64), nativefixture.Observation{Boot: "inspection-boot"}); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("wrong challenge: %v", err)
	}
	if challenge == "" {
		t.Fatal("challenge missing")
	}
}

func TestMaintenanceSettlementEligibilityUsesPreparationOwner(t *testing.T) {
	store, op, _, _ := nativeMaintenanceFixture(t)
	for _, native := range []settlementnative.OperatorDispositionNative{nil, nativefixture.Observation{Boot: "inspection-boot"}} {
		opfixture.Must(t, ObserveMaintenanceContext(t.Context(), store, op.request.IdentityID(), settlementrecord.MaintenanceQueue{}, native, taskdir.ProveControlReads, func(observed MaintenanceObservation) error {
			if observed.SettlementEligible != (native != nil) || observed.Permission {
				t.Fatal("eligibility was not derived from native preparation evidence")
			}
			return nil
		}))
	}
}

func TestMaintenanceAfterUnlaunchedRecoveryFencePrecedesSettlementEligibility(t *testing.T) {
	store, request, binding := opfixture.New(t)
	binding.WorkerExitProof = contract.WorkerExitProofGuardianWaitV1
	binding.RunnerOwnership = taskmeta.RunnerOwnershipManaged
	created := time.Now().UTC().Add(-2 * contract.AdmissionTimeout)
	op, err := OpenOperationContext(t.Context(), store, request, binding, created)
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })
	_, err = op.ClaimSubmissionContext(t.Context(), created.Add(time.Second))
	opfixture.Must(t, err)
	_, err = op.SealLifetimeUnlaunchedContext(t.Context())
	opfixture.Must(t, err)
	native := nativefixture.Observation{Boot: "unrelated-boot", Live: true}
	opfixture.Must(t, ObserveMaintenanceContext(t.Context(), store, op.request.IdentityID(), settlementrecord.MaintenanceQueue{}, native, taskdir.ProveControlReads, func(observed MaintenanceObservation) error {
		if !observed.canonicalClosed || observed.SettlementEligible || observed.HistoricalExit || observed.Lifetime.PreparationOnly || observed.Permission {
			t.Fatal("canonical unlaunched recovery acquired settlement requirements")
		}
		return nil
	}))
}

// These records exercise passive policy only: no cgroup or process is created.
func pendingMaintenanceFixture(t *testing.T, kind string) (*taskdir.Store, *Operation, taskdir.RootPin, settlementrecord.MaintenanceQueue) {
	t.Helper()
	store, request, binding := opfixture.New(t)
	binding.WorkerExitProof, binding.RunnerOwnership = contract.WorkerExitProofGuardianWaitV1, taskmeta.RunnerOwnershipManaged
	op, err := OpenOperationContext(t.Context(), store, request, binding, time.Now())
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })
	owner, err := op.AcquireLifetimeOwner(t.Context())
	opfixture.OwnLifetime(t, owner)
	opfixture.Must(t, err)
	facts := lifetimefixture.Facts(op.Deadline())
	facts.BootID = "linux:11111111-1111-1111-1111-111111111111"
	if kind == "exact" {
		facts.ScopeKind, facts.Assurance = lifetimerecord.LifetimeScopeCgroupV2, lifetimerecord.LifetimeAssuranceExact
	}
	_, err = op.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{ScopeKind: facts.ScopeKind, Assurance: facts.Assurance, ScopePlan: "pending-inspection-policy", BootID: facts.BootID, Deadline: facts.Deadline})
	opfixture.Must(t, err)
	if kind != "intent-only" {
		_, err = op.RecordLifetimeRegistrationContext(t.Context(), facts)
		opfixture.Must(t, err)
	}
	if kind != "intent-only" && kind != "registered-before-worker" {
		_, err = op.RecordLifetimeWorkerContext(t.Context(), lifetimefacts.LifetimeWorkerFacts{PID: 1234, ProcessStart: "recorded-worker", BootID: facts.BootID})
		opfixture.Must(t, err)
	}
	opfixture.Must(t, owner.Release())
	pin, err := store.PinRootContext(t.Context())
	opfixture.Must(t, err)
	return store, op, pin, settlementrecord.MaintenanceQueue{Label: op.request.Label, State: settlementrecord.MaintenanceQueueAbsent}
}

func TestMaintenanceTrackedRecoveryDoesNotRequireSettlement(t *testing.T) {
	for _, kind := range []string{"intent-only", "registered-before-worker", "exact", "previous-boot-cooperative"} {
		t.Run(kind, func(t *testing.T) {
			store, op, pin, queue := pendingMaintenanceFixture(t, kind)
			native := nativefixture.Observation{Boot: "linux:11111111-1111-1111-1111-111111111111"}
			if kind == "previous-boot-cooperative" {
				native.Boot = "linux:22222222-2222-2222-2222-222222222222"
			}
			opfixture.Must(t, ObserveMaintenanceContext(t.Context(), store, op.request.IdentityID(), settlementrecord.MaintenanceQueue{}, native, taskdir.ProveControlReads, func(observed MaintenanceObservation) error {
				if !observed.RecoveryPending || observed.SettlementEligible || observed.Permission || observed.canonicalClosed {
					t.Fatal("valid tracked recovery became settlement or closure")
				}
				return nil
			}))
			if _, _, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native); err == nil {
				t.Fatal("tracked recovery was accepted as human settlement")
			}
		})
	}
}

func TestMaintenancePreviousBootDispositionRoutesCanonicalRecovery(t *testing.T) {
	store, op, pin, queue := pendingMaintenanceFixture(t, "previous-boot-cooperative")
	beforeReboot := nativefixture.Observation{Boot: "linux:11111111-1111-1111-1111-111111111111"}
	_, challenge, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, beforeReboot)
	opfixture.Must(t, err)
	_, err = op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, beforeReboot)
	opfixture.Must(t, err)
	afterReboot := nativefixture.Observation{Boot: "linux:22222222-2222-2222-2222-222222222222"}
	opfixture.Must(t, ObserveMaintenanceContext(t.Context(), store, op.request.IdentityID(), settlementrecord.MaintenanceQueue{}, afterReboot, taskdir.ProveControlReads, func(observed MaintenanceObservation) error {
		if !observed.RecoveryPending || observed.Disposition != nil || observed.SettlementEligible || observed.Permission || observed.canonicalClosed {
			t.Fatal("previous-boot human permission displaced canonical recovery")
		}
		return nil
	}))
	if _, _, err = op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, afterReboot); err == nil {
		t.Fatal("previous-boot disposition made preparation eligible")
	}
}

func TestMaintenancePreviousBootIgnoresPriorDevicePermissionOnlyForObservation(t *testing.T) {
	store, op, pin, queue := pendingMaintenanceFixture(t, "previous-boot-cooperative")
	beforeReboot := nativefixture.Observation{Boot: "linux:11111111-1111-1111-1111-111111111111"}
	subject, _, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, beforeReboot)
	opfixture.Must(t, err)
	// Seed a contract-valid permission from a different physical device. This
	// is historical policy data, not proof of a native reboot or device change.
	subject.RootDevice ^= 1
	challenge, err := settlementrecord.MaintenanceDispositionChallenge(subject)
	opfixture.Must(t, err)
	prior := settlementrecord.MaintenanceDispositionRecord{SchemaVersion: task.SchemaVersion, Subject: subject, Challenge: challenge, ConfirmedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	opfixture.Must(t, settlementrecord.ValidateMaintenanceDisposition(&prior))
	created, err := op.control.Put(recordname.Disposition, prior)
	opfixture.Must(t, err)
	if !created {
		t.Fatal("prior-device permission fixture was not newly seeded")
	}
	if _, err = op.ReadMaintenanceDispositionContext(t.Context(), pin); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("historical reader relaxed the physical pin: %v", err)
	}
	if _, err = op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, beforeReboot); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("confirmation relaxed the physical pin: %v", err)
	}
	if err = ObserveMaintenanceContext(t.Context(), store, op.request.IdentityID(), settlementrecord.MaintenanceQueue{}, beforeReboot, taskdir.ProveControlReads, func(MaintenanceObservation) error { return nil }); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("same-boot observation relaxed the physical pin: %v", err)
	}
	afterReboot := nativefixture.Observation{Boot: "linux:22222222-2222-2222-2222-222222222222"}
	opfixture.Must(t, ObserveMaintenanceContext(t.Context(), store, op.request.IdentityID(), settlementrecord.MaintenanceQueue{}, afterReboot, taskdir.ProveControlReads, func(observed MaintenanceObservation) error {
		if !observed.RecoveryPending || observed.Disposition != nil || observed.SettlementEligible || observed.Permission || observed.canonicalClosed {
			t.Fatal("prior-device optional permission blocked or authorized previous-boot recovery")
		}
		return nil
	}))
	if _, _, err = op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, afterReboot); err == nil {
		t.Fatal("previous-boot prior-device permission authorized preparation")
	}
}

func TestMaintenanceTrackedRecoveryStillFaultsOnUnprovableFacts(t *testing.T) {
	for _, fault := range []string{"unknown-boot", "malformed-worker-link", "invalid-claim", "unclassified-record", "missing-owner"} {
		t.Run(fault, func(t *testing.T) {
			store, op, _, _ := pendingMaintenanceFixture(t, "exact")
			dir := filepath.Join(store.Root, "inspections", op.request.IdentityID())
			native := nativefixture.Observation{Boot: "linux:11111111-1111-1111-1111-111111111111"}
			switch fault {
			case "unknown-boot":
				native.Boot = "unknown-legacy-boot"
			case "malformed-worker-link":
				worker, err := op.ReadLifetimeWorkerContext(t.Context())
				opfixture.Must(t, err)
				worker.RegistrationSHA256 = taskdigest.ComputeSHA256([]byte("different-registration"))
				data, err := controlrecord.MarshalCanonical(worker)
				opfixture.Must(t, err)
				opfixture.Must(t, os.WriteFile(filepath.Join(dir, controlpath.WorkerName), data, 0o600))
			case "invalid-claim":
				opfixture.Must(t, os.WriteFile(filepath.Join(dir, recordname.Start), []byte("{}"), 0o600))
			case "unclassified-record":
				opfixture.Must(t, os.WriteFile(filepath.Join(dir, "unknown.json"), []byte("{}"), 0o600))
			case "missing-owner":
				opfixture.Must(t, os.Remove(filepath.Join(dir, ".lifetime-owner.lock")))
			}
			called := false
			err := ObserveMaintenanceContext(t.Context(), store, op.request.IdentityID(), settlementrecord.MaintenanceQueue{}, native, taskdir.ProveControlReads, func(MaintenanceObservation) error { called = true; return nil })
			var fact *controlfact.ControlFactError
			if err == nil || called || !errors.As(err, &fact) || fact.Name == "" || fact.ResourceID != op.request.IdentityID() || errors.Is(err, task.ErrLockBusy) || errors.Is(err, guardianclosure.ErrProofPending) {
				t.Fatalf("tracked recovery hid a malformed or unobservable fact: callback=%v error=%v", called, err)
			}
		})
	}
}

func TestMaintenanceSettlementEligibilityRejectsPreparationRefusals(t *testing.T) {
	for _, name := range []string{controlpath.IntentName, recordname.Start, recordname.Completion, "unknown.json", ".lifetime-owner.lock", "different-boot", "live-worker"} {
		t.Run(name, func(t *testing.T) {
			store, op, pin, queue := nativeMaintenanceFixture(t)
			native := nativefixture.Observation{Boot: "inspection-boot"}
			dir := filepath.Join(store.Root, "inspections", op.request.IdentityID())
			switch name {
			case controlpath.IntentName, ".lifetime-owner.lock":
				opfixture.Must(t, os.Remove(filepath.Join(dir, name)))
			case "different-boot":
				native.Boot = "another-boot"
			case "live-worker":
				native.Live = true
			default:
				opfixture.Must(t, os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o600))
			}
			if _, _, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native); err == nil {
				t.Fatal("invalid fixture unexpectedly allowed preparation")
			}
			called := false
			err := ObserveMaintenanceContext(t.Context(), store, op.request.IdentityID(), settlementrecord.MaintenanceQueue{}, native, taskdir.ProveControlReads, func(MaintenanceObservation) error {
				called = true
				return nil
			})
			if err == nil || called {
				t.Fatalf("preparation refusal exposed eligibility: callback=%v error=%v", called, err)
			}
			if name != "live-worker" {
				var fact *controlfact.ControlFactError
				if !errors.As(err, &fact) || fact.ResourceKind != "inspection" || fact.ResourceID != op.request.IdentityID() || fact.Name == "" {
					t.Fatalf("ineligible evidence lost its typed fact: %v", err)
				}
			}
		})
	}
}

func TestInspectionSettlementRejectsStaleInventoryAndBusyOwner(t *testing.T) {
	_, op, pin, queue := nativeMaintenanceFixture(t)
	native := nativefixture.Observation{Boot: "inspection-boot"}
	owner, err := op.TryAcquireLifetimeOwner(t.Context())
	opfixture.OwnLifetime(t, owner)
	opfixture.Must(t, err)
	if _, _, err = op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native); !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("owned inspection returned %v", err)
	}
	opfixture.Must(t, owner.Release())
	_, challenge, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native)
	opfixture.Must(t, err)
	result, err := resultrecord.New(contract.ResultUnavailable, nil, op.digest, op.factsLimit())
	opfixture.Must(t, err)
	_, err = op.control.Put(recordname.Result, result)
	opfixture.Must(t, err)
	if _, err = op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, native); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("changed inventory confirmation returned %v", err)
	}
}

func TestInspectionSettlementMissingOwnerCannotCreateEvidence(t *testing.T) {
	store, request, binding := opfixture.New(t)
	op, err := OpenOperation(store, request, binding, time.Now())
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })
	pin, err := store.PinRootContext(t.Context())
	opfixture.Must(t, err)
	queue := settlementrecord.MaintenanceQueue{Label: op.request.Label, State: settlementrecord.MaintenanceQueueAbsent}
	if _, _, err = op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, nativefixture.Observation{Boot: "inspection-boot"}); err == nil {
		t.Fatal("missing historical ownership accepted")
	}
	if _, err = os.Stat(filepath.Join(store.Root, "inspections", request.TaskID, ".lifetime-owner.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("prepare provisioned lifetime ownership: %v", err)
	}
}

var errInspectionDispositionBarrier = errors.New("injected inspection disposition barrier failure")

type maintenanceDispositionBarrierFault struct {
	faultfixture.BaseFaultInjector
	failed bool
}

func (f *maintenanceDispositionBarrierFault) OnPostLinkDirBarrier(path string) error {
	if filepath.Base(path) == recordname.Disposition && !f.failed {
		f.failed = true
		return errInspectionDispositionBarrier
	}
	return nil
}

func TestInspectionSettlementPostLinkFaultRetainsExactWinner(t *testing.T) {
	store, op, pin, queue := nativeMaintenanceFixture(t)
	native := nativefixture.Observation{Boot: "inspection-boot"}
	_, challenge, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native)
	opfixture.Must(t, err)
	fault := &maintenanceDispositionBarrierFault{}
	store.SetFaultInjector(fault)
	winner, confirmErr := op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, native)
	store.SetFaultInjector(nil)
	if !fault.failed || !errors.Is(confirmErr, errInspectionDispositionBarrier) || winner == nil {
		t.Fatalf("post-link result: fault=%v winner=%v err=%v", fault.failed, winner != nil, confirmErr)
	}
	repeated, err := op.ConfirmMaintenanceDispositionContext(t.Context(), pin, settlementrecord.MaintenanceQueue{}, challenge, nil)
	opfixture.Must(t, err)
	if *repeated != *winner {
		t.Fatal("ambiguous publication changed immutable winner")
	}
}

func TestInspectionSettlementDoesNotIgnoreUnrelatedStage(t *testing.T) {
	store, op, pin, queue := nativeMaintenanceFixture(t)
	native := nativefixture.Observation{Boot: "inspection-boot"}
	_, challenge, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native)
	opfixture.Must(t, err)
	_, err = op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, native)
	opfixture.Must(t, err)
	stage := filepath.Join(store.Root, "inspections", op.request.IdentityID(), "stage."+strings.Repeat("a", 32)+".tmp")
	opfixture.Must(t, os.WriteFile(stage, []byte(`{"unrelated":true}`), 0o600))
	if _, err = op.ReadMaintenanceDispositionContext(t.Context(), pin); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unrelated staging evidence was ignored: %v", err)
	}
}

// maintenanceBarrierCount counts directory barriers.
type maintenanceBarrierCount struct {
	faultfixture.BaseFaultInjector
	barriers int
}

func (c *maintenanceBarrierCount) OnDirBarrier(string) error {
	c.barriers++
	return nil
}

// A maintenance report reads an inspection's state without any barrier; a
// caller that acts on the same state proves the records it read.
func TestMaintenanceObservationSyncsOnlyForACallerThatActs(t *testing.T) {
	store, op, _, _ := nativeMaintenanceFixture(t)
	native := nativefixture.Observation{Boot: "inspection-boot"}
	observe := func(reading taskdir.ControlReading) (int, error) {
		count := &maintenanceBarrierCount{}
		store.SetFaultInjector(count)
		defer store.SetFaultInjector(nil)
		err := ObserveMaintenanceContext(t.Context(), store, op.request.IdentityID(), settlementrecord.MaintenanceQueue{}, native, reading, func(MaintenanceObservation) error { return nil })
		return count.barriers, err
	}
	if barriers, err := observe(taskdir.ObserveControlReads); err != nil || barriers != 0 {
		t.Fatalf("maintenance report = %v with %d barriers, want none", err, barriers)
	}
	if barriers, err := observe(taskdir.ProveControlReads); err != nil || barriers == 0 {
		t.Fatalf("acting maintenance read = %v with %d barriers, want its proof", err, barriers)
	}
}
