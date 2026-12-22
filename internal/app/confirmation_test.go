package app

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/publicjson"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/settlementcase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskids"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorfixturestore "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/store"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

func inspectionSettlementOperation(t *testing.T, f *historicalSupervisorFixture, when time.Time, managed bool) *inspectionop.Operation {
	t.Helper()
	binding := inspectioncontract.Binding{DefinitionRevision: "inspection-v1", DefinitionSHA256: strings.Repeat("a", 64), HelperExecutable: f.runner, WorkerExecutable: f.runner, ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1, RunnerOwnership: metarecord.RunnerOwnershipManaged, Supervisor: f.meta.SupervisorConfig}
	if managed {
		binding.WorkerExitProof = inspectioncontract.WorkerExitProofGuardianWaitV1
	}
	op, err := inspectionop.OpenOperation(f.store, f.req, binding, when)
	settlementcase.Require(t, err)
	t.Cleanup(func() { settlementcase.Require(t, op.Close()) })
	return op
}

// Synthetic absent process slots exercise CLI wiring only. Native acceptance
// separately records an owned child's observed identity and actual Wait.
func recordInspectionSettlementLifetime(t *testing.T, op *inspectionop.Operation) {
	t.Helper()
	recordInspectionSettlementLifetimeKind(t, op, "cooperative")
}

func recordInspectionSettlementLifetimeKind(t *testing.T, op *inspectionop.Operation, kind string) {
	t.Helper()
	boot, err := bootid.Current()
	settlementcase.Require(t, err)
	owner, err := ownerlease.Acquire(t.Context(), t, op.AcquireLifetimeOwner)
	settlementcase.Require(t, err)
	defer func() { settlementcase.Require(t, owner.Release()) }()
	scope, assurance := lifetimerecord.LifetimeScopeProcessGroup, lifetimerecord.LifetimeAssuranceCooperative
	if kind == "exact" {
		scope, assurance = lifetimerecord.LifetimeScopeCgroupV2, lifetimerecord.LifetimeAssuranceExact
	}
	_, err = op.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{ScopeKind: scope, Assurance: assurance, ScopePlan: "inspection-settlement", BootID: boot, Deadline: op.Deadline()})
	settlementcase.Require(t, err)
	if kind == "intent-only" {
		return
	}
	_, err = op.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{ScopeKind: scope, Assurance: assurance, ScopeID: "inspection-settlement", BootID: boot, Deadline: op.Deadline()})
	settlementcase.Require(t, err)
	self, err := processwatch.ObserveProcess(os.Getpid())
	settlementcase.Require(t, err)
	_, err = op.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{PID: 1 << 30, ProcessStart: self.StartToken(), BootID: boot})
	settlementcase.Require(t, err)
}

func TestInspectionSettlementCLIReadOnlyPrepareConfirmAndHistoricalWinner(t *testing.T) {
	f := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	historicalqueue.Ended(t, f.statusPath, f.req, f.receipt.NumericTaskID)
	op := inspectionSettlementOperation(t, f, time.Now(), true)
	recordInspectionSettlementLifetime(t, op)
	args := Arguments{Values: commandinput.Values{Root: f.root, TaskID: op.Request().IdentityID(), SettlementOptions: commandinput.SettlementOptions{SettlementKind: "inspection", SettlementPrepare: true}}}
	deps := f.dependencies()
	before := supervisorfixturestore.SnapshotStore(t, f.root)
	prepared := settleContext(t.Context(), args, deps)
	if prepared.code != 0 || prepared.response.Settlement == nil {
		t.Fatalf("prepare: code=%d err=%v", prepared.code, prepared.err)
	}
	if !reflect.DeepEqual(before, supervisorfixturestore.SnapshotStore(t, f.root)) {
		t.Fatal("inspection preparation mutated root")
	}
	response := prepared.response.Settlement
	if response.TargetKind != "inspection" || response.OperationID != args.TaskID || response.NativeExecution != "unknown" || response.Permission != taskdisposition.OperatorPermissionSupervisorMaintenance {
		t.Fatalf("unexpected prepared inspection response %+v", response)
	}
	args.SettlementPrepare = false
	args.SettlementConfirm = response.Challenge
	confirmed := settleContext(t.Context(), args, deps)
	if confirmed.code != 0 || confirmed.response.Settlement == nil || confirmed.response.Settlement.AdministrativeState != "settled" {
		t.Fatalf("confirm: code=%d err=%v", confirmed.code, confirmed.err)
	}
	deps.InitialSupervisorExecutable = filepath.Join(t.TempDir(), "removed", "pueue")
	repeated := settleContext(t.Context(), args, deps)
	if repeated.code != 0 || !reflect.DeepEqual(confirmed.response.Settlement, repeated.response.Settlement) {
		t.Fatalf("matching winner depended on current transport: code=%d err=%v", repeated.code, repeated.err)
	}
}

func TestInspectionSettlementCLITrackedRecoveryBeforeObsoleteExecutableProbe(t *testing.T) {
	for _, kind := range []string{"intent-only", "exact"} {
		t.Run(kind, func(t *testing.T) {
			f := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
			// Record an obsolete pair without removing the component owner's
			// actual installation or changing its cleanup authority.
			removed := filepath.Join(t.TempDir(), "removed")
			f.meta.SupervisorConfig.ClientExecutable = filepath.Join(removed, "pueue")
			f.meta.SupervisorConfig.DaemonExecutable = filepath.Join(removed, "pueued")
			op := inspectionSettlementOperation(t, f, time.Now(), true)
			recordInspectionSettlementLifetimeKind(t, op, kind)
			deps := f.dependencies()
			deps.InitialSupervisorExecutable = filepath.Join(removed, "pueue")
			var commands atomic.Int32
			deps.SupervisorOptions.Observer = func(queueprotocol.CommandEvent) { commands.Add(1) }
			args := Arguments{Values: commandinput.Values{Root: f.root, TaskID: op.Request().IdentityID(), SettlementOptions: commandinput.SettlementOptions{SettlementKind: "inspection", SettlementPrepare: true}}}
			before := supervisorfixturestore.SnapshotStore(t, f.root)
			result := settleContext(t.Context(), args, deps)
			var fact *controlfact.ControlFactError
			if result.code == 0 || !errors.As(result.err, &fact) || fact.ReasonCode != "automatic_recovery_available" || fact.NextAction != "run_supervisor_ensure_owner" {
				t.Fatalf("tracked recovery preflight: code=%d err=%v fact=%+v", result.code, result.err, fact)
			}
			if result.response.Settlement != nil || commands.Load() != 0 {
				t.Fatal("tracked recovery produced a human challenge or probed a supervisor executable")
			}
			if !reflect.DeepEqual(before, supervisorfixturestore.SnapshotStore(t, f.root)) {
				t.Fatal("tracked recovery preparation mutated root")
			}
		})
	}
}

func TestInspectionSettlementCLIAutomaticPathsBeforeMissingExecutableProbe(t *testing.T) {
	for _, completed := range []bool{true, false} {
		name := "expired-unstarted"
		reason := "automatic_recovery_available"
		if completed {
			name = "historical-terminal"
			reason = "maintenance_already_eligible"
		}
		t.Run(name, func(t *testing.T) {
			f := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
			start := time.Now().Add(-time.Hour)
			op := inspectionSettlementOperation(t, f, start, !completed)
			_, err := op.ClaimSubmissionContext(t.Context(), start.Add(time.Millisecond))
			settlementcase.Require(t, err)
			if completed {
				_, err = op.ClaimStart(start.Add(time.Second))
				settlementcase.Require(t, err)
				settlementcase.Require(t, op.RecordReceipt(42))
				settlementcase.Require(t, op.Complete(inspectioncontract.ResultEligible, []byte(`{"eligible":true}`), start.Add(2*time.Second)))
				settlementcase.Require(t, op.RecordWorkerSuccess(42))
			}
			deps := f.dependencies()
			deps.InitialSupervisorExecutable = filepath.Join(t.TempDir(), "removed", "pueue")
			args := Arguments{Values: commandinput.Values{Root: f.root, TaskID: op.Request().IdentityID(), SettlementOptions: commandinput.SettlementOptions{SettlementKind: "inspection", SettlementPrepare: true}}}
			before := supervisorfixturestore.SnapshotStore(t, f.root)
			result := settleContext(t.Context(), args, deps)
			var fact *controlfact.ControlFactError
			if result.code == 0 || !errors.As(result.err, &fact) || fact.ReasonCode != reason || fact.NextAction != "run_supervisor_ensure_owner" {
				t.Fatalf("automatic preflight: code=%d err=%v fact=%+v", result.code, result.err, fact)
			}
			if !reflect.DeepEqual(before, supervisorfixturestore.SnapshotStore(t, f.root)) {
				t.Fatal("automatic preflight mutated root")
			}
		})
	}
}

func TestInspectionSettlementCLINotFoundNamesNamespace(t *testing.T) {
	f := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	result := settleContext(t.Context(), Arguments{Values: commandinput.Values{Root: f.root, TaskID: strings.Repeat("f", 32), SettlementOptions: commandinput.SettlementOptions{SettlementKind: "inspection", SettlementPrepare: true}}}, f.dependencies())
	var fact *controlfact.ControlFactError
	if result.code == 0 || !errors.As(result.err, &fact) || fact.ResourceKind != "inspection" || fact.ResourceID != strings.Repeat("f", 32) {
		t.Fatalf("inspection not found: code=%d err=%v", result.code, result.err)
	}
}

func TestInspectionSettlementArgumentsChooseExplicitNamespace(t *testing.T) {
	args, err := ParseArguments([]string{"settle", taskids.First, "--kind", "inspection", "--prepare", "--json"})
	settlementcase.Require(t, err)
	if args.SettlementKind != "inspection" || !args.SettlementPrepare {
		t.Fatalf("inspection namespace not preserved: %+v", args)
	}
	if _, err = ParseArguments([]string{"settle", taskids.First, "--kind", "workspace", "--prepare"}); err == nil {
		t.Fatal("unimplemented settlement namespace accepted")
	}
}

var errInjectedSettlementAcknowledgement = errors.New("injected settlement acknowledgement failure")

// settlementAcknowledgementFault fails the publication barrier of the
// inspection disposition once, leaving the linked winner for the
// transaction's own final proof.
type settlementAcknowledgementFault struct {
	faultfixture.BaseFaultInjector
	failed bool
}

func (f *settlementAcknowledgementFault) OnPostLinkDirBarrier(path string) error {
	if filepath.Base(path) == "operator-disposition.json" && !f.failed {
		f.failed = true
		return errInjectedSettlementAcknowledgement
	}
	return nil
}

// A confirmation that fails reports no settlement, even when the winner it
// wrote was proven afterwards; the retry reads that winner and reports it.
func TestInspectionSettlementFailureProjectsNoSettlement(t *testing.T) {
	f := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	historicalqueue.Ended(t, f.statusPath, f.req, f.receipt.NumericTaskID)
	op := inspectionSettlementOperation(t, f, time.Now(), true)
	recordInspectionSettlementLifetime(t, op)
	args := Arguments{Values: commandinput.Values{Root: f.root, TaskID: op.Request().IdentityID(), SettlementOptions: commandinput.SettlementOptions{SettlementKind: "inspection", SettlementPrepare: true}}}
	deps := f.dependencies()
	prepared := settleContext(t.Context(), args, deps)
	if prepared.code != 0 || prepared.response.Settlement == nil {
		t.Fatalf("prepare: code=%d err=%v", prepared.code, prepared.err)
	}
	args.SettlementPrepare, args.SettlementConfirm = false, prepared.response.Settlement.Challenge

	fault := &settlementAcknowledgementFault{}
	f.store.SetFaultInjector(fault)
	failedConfirm := settleInspectionContext(t.Context(), args, f.store, controlresponse.New("settle"), deps)
	f.store.SetFaultInjector(nil)
	if !fault.failed || failedConfirm.code == 0 || !errors.Is(failedConfirm.err, errInjectedSettlementAcknowledgement) {
		t.Fatalf("confirmation over a failed acknowledgement: fault=%t code=%d err=%v", fault.failed, failedConfirm.code, failedConfirm.err)
	}
	if failedConfirm.response.Settlement != nil {
		t.Fatalf("failed confirmation projected settlement %+v", failedConfirm.response.Settlement)
	}
	retried := settleContext(t.Context(), args, deps)
	if retried.code != 0 || retried.response.Settlement == nil || retried.response.Settlement.AdministrativeState != "settled" {
		t.Fatalf("retry: code=%d err=%v", retried.code, retried.err)
	}
}

func TestInspectionSettlementRejectsInvalidSubmissionWithoutDisclosingIt(t *testing.T) {
	const privateTimestamp = "private-timestamp-sentinel"
	for _, kind := range []string{"timestamp", "identity", "window"} {
		t.Run(kind, func(t *testing.T) {
			f := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
			created := time.Now().UTC()
			op := inspectionSettlementOperation(t, f, created, true)
			settlementcase.Require(t, op.RecordReceiptContext(t.Context(), 7))
			recordInspectionSettlementLifetime(t, op)
			id := op.Request().IdentityID()
			claim := inspectioncontract.SubmissionRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: op.Digest(), CreatedAt: created.Format(time.RFC3339Nano)}
			switch kind {
			case "timestamp":
				claim.CreatedAt = privateTimestamp
			case "window":
				claim.CreatedAt = created.Add(-time.Second).Format(time.RFC3339Nano)
			case "identity":
				claim.RequestSHA256 = strings.Repeat("b", 64)
			}
			data, err := controlrecord.MarshalCanonical(claim)
			settlementcase.Require(t, err)
			settlementcase.Require(t, os.WriteFile(filepath.Join(f.root, "inspections", id, "submission.json"), data, 0o600))
			args := Arguments{Values: commandinput.Values{Root: f.root, TaskID: id, SettlementOptions: commandinput.SettlementOptions{SettlementKind: "inspection", SettlementPrepare: true}}}
			result := settleContext(t.Context(), args, f.dependencies())
			requireInvalidSubmissionFact(t, result, id, privateTimestamp)
			var parseErr *time.ParseError
			if kind == "timestamp" && !errors.As(result.err, &parseErr) {
				t.Errorf("lost timestamp failure: %v", result.err)
			}
			if kind == "identity" && (!errors.Is(result.err, taskfault.ErrIdentityMismatch) || !errors.Is(result.err, task.ErrEvidenceFault)) {
				t.Errorf("lost claim identity mismatch: %v", result.err)
			}
		})
	}
}

func requireInvalidSubmissionFact(t *testing.T, result commandResult, id, privateTimestamp string) {
	t.Helper()
	out := publicjson.RoundTrip(t, "settle", result.response, result.err)
	if result.code != 1 || out.Settlement != nil || strings.Contains(out.Error, privateTimestamp) {
		t.Fatalf("invalid submission: code=%d error=%q settlement=%+v", result.code, out.Error, out.Settlement)
	}
	fact := out.ControlFact
	if fact == nil || fact.FactKind != "evidence" || fact.ResourceID != id || fact.ResourceKind != "inspection" ||
		fact.Name != "submission.json" || fact.ReasonCode != "invalid_evidence_record" || fact.NextAction != "stop_and_report" {
		t.Errorf("invalid submission fact: %+v", fact)
	}
}
