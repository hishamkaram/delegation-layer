package submissionclaim

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	admissionsupervisorfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	launchfixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspacecase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspaceretry"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspacebinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	workspacepending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operationfiles"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

// workspaceSubmissionFixture is a forget helper of a ready private
// generation awaiting its create-once submission, counting queue adds.
type workspaceSubmissionFixture struct {
	store     *taskdir.Store
	operation *workspaceoperation.Operation
	options   workspacesubmission.OperationOptions
	adds      *atomic.Int32
	guard     string
}

func newWorkspaceSubmissionFixture(t *testing.T, bind workspacecase.Bind) workspaceSubmissionFixture {
	t.Helper()
	fixture := recoveryfixture.NewRecoveryFixture(t)
	supervisor, _ := terminalfixture.NewSupervisor(t, fixture.Store)
	request := workspaceretry.Request(t, fixture, workspace.OperationForget)
	request.Supervisor = supervisor.Binding()
	request.WorkerExecutable = launchfixture.Executable(t)
	request.WorkerSHA256 = ""
	request.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	operation := recoveryfixture.OpenSelectionOperation(t, fixture, request)
	intent, err := fixture.Resource.ForgetIntent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = fixture.Resource.AssociateOperation(t.Context(), workspacebinding.ForgetPurpose(intent), request); err != nil {
		t.Fatal(err)
	}
	adds := &atomic.Int32{}
	options := pueue.Options{Environment: os.Environ(), Observer: func(event queueprotocol.CommandEvent) {
		if event.Stage == "entry" && slices.Contains(event.Argv, "add") {
			adds.Add(1)
		}
	}}
	deps := workspacecase.Inputs{InitialSupervisorExecutable: supervisor.Binding().ClientExecutable, SupervisorOptions: options}
	return workspaceSubmissionFixture{
		store: fixture.Store, operation: operation, options: bind(deps), adds: adds,
		guard: filepath.Join(operationfiles.OperationDirectory(fixture.Store, request.OperationID), "submission.json"),
	}
}

// requireNothingSubmitted checks that a refused submission left no guard, no
// queue row and no receipt.
func (f workspaceSubmissionFixture) requireNothingSubmitted(t *testing.T, step string) {
	t.Helper()
	if _, statErr := os.Lstat(f.guard); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("%s claimed the submission guard: %v", step, statErr)
	}
	if _, receiptErr := f.operation.Receipt(t.Context()); !task.RecordAbsent(receiptErr) || f.adds.Load() != 0 {
		t.Fatalf("%s added %d rows, receipt error %v; want none", step, f.adds.Load(), receiptErr)
	}
}

// requireOneSubmission checks the retry claimed the guard and committed the
// receipt of the single queue row it added.
func (f workspaceSubmissionFixture) requireOneSubmission(t *testing.T) {
	t.Helper()
	if err := workspacesubmission.SubmitOperation(t.Context(), f.store, f.operation, f.options); err != nil {
		t.Fatalf("submission retry: %v", err)
	}
	if _, statErr := os.Lstat(f.guard); statErr != nil {
		t.Fatalf("retry did not claim the submission guard: %v", statErr)
	}
	receipt, err := f.operation.Receipt(t.Context())
	if err != nil || receipt.NumericTaskID != 9 || f.adds.Load() != 1 {
		t.Fatalf("retry receipt = %+v, %v after %d adds; want the one added queue row 9", receipt, err, f.adds.Load())
	}
}

// The submission gate proves the private supervisor authority before a
// workspace helper's create-once submission guard is claimed or any queue
// row is added. When that proof fails, submission returns the uncertainty
// with no guard and no row, so the retry repeats the proof and then submits.
func SubmissionClaimsItsGuardOnlyAfterTheGateProves(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("a superuser opens an unreadable directory, so its barrier cannot be failed natively")
	}
	f := newWorkspaceSubmissionFixture(t, bind)
	private := filepath.Join(f.store.Root, ".supervisor")
	info, err := os.Stat(private)
	if err != nil {
		t.Fatal(err)
	}
	restore := func() {
		if chmodErr := os.Chmod(private, info.Mode().Perm()); chmodErr != nil {
			t.Errorf("restore private supervisor directory permissions: %v", chmodErr)
		}
	}
	t.Cleanup(restore)
	if err = os.Chmod(private, 0o300); err != nil {
		t.Fatal(err)
	}
	err = workspacesubmission.SubmitOperation(t.Context(), f.store, f.operation, f.options)
	restore()
	if !errors.Is(err, prooferr.ErrUncertainDurability) || workspacepending.PendingError(err) {
		t.Fatalf("submission over an unprovable gate = %v; want uncertain durability", err)
	}
	f.requireNothingSubmitted(t, "gate refusal")
	f.requireOneSubmission(t)
}

// refuseGuardWrite fails writing the stage of one create-once guard once,
// before anything is linked.
type refuseGuardWrite struct {
	faultfixture.BaseFaultInjector
	name    string
	failure error
	refused bool
}

func (f *refuseGuardWrite) OnStageWrite(destPath string, data []byte) (int, error) {
	if filepath.Base(destPath) == f.name && !f.refused {
		f.refused = true
		return 0, f.failure
	}
	return len(data), nil
}

// A claim that fails after the gate proved, for any reason but an earlier
// claim, submitted nothing: submission returns that failure rather than
// treating the guard as consumed and waiting on a row that never exists.
func SubmissionReturnsAFailedClaim(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	f := newWorkspaceSubmissionFixture(t, bind)
	fault := &refuseGuardWrite{name: "submission.json", failure: errors.New("injected guard write failure")}
	f.store.SetFaultInjector(fault)
	t.Cleanup(func() { f.store.SetFaultInjector(nil) })
	err := workspacesubmission.SubmitOperation(t.Context(), f.store, f.operation, f.options)
	f.store.SetFaultInjector(nil)
	if !fault.refused || !errors.Is(err, fault.failure) || errors.Is(err, prooferr.ErrUncertainDurability) || workspacepending.PendingError(err) {
		t.Fatalf("submission over a failed claim = %v (refused=%t); want the claim failure", err, fault.refused)
	}
	f.requireNothingSubmitted(t, "failed claim")
	f.requireOneSubmission(t)
}

// claimGuardFirst publishes the identical create-once guard a concurrent
// submitter would have claimed just before this submitter's own claim links
// it.
type claimGuardFirst struct {
	faultfixture.BaseFaultInjector
	claimed bool
	err     error
}

func (f *claimGuardFirst) OnStageWrite(destPath string, data []byte) (int, error) {
	if filepath.Base(destPath) == "submission.json" && !f.claimed {
		f.claimed = true
		f.err = os.WriteFile(destPath, data, 0o600)
	}
	return len(data), nil
}

// A submitter that finds the guard unclaimed can still lose it to a
// concurrent submitter before its own claim under the supervisor lease. The
// create-once claim then refuses it, and it only recovers that submission:
// it adds no row and commits no receipt.
func SubmissionRecoversAGuardClaimedAfterItsCheck(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	f := newWorkspaceSubmissionFixture(t, bind)
	race := &claimGuardFirst{}
	f.store.SetFaultInjector(race)
	t.Cleanup(func() { f.store.SetFaultInjector(nil) })
	err := workspacesubmission.SubmitOperation(t.Context(), f.store, f.operation, f.options)
	f.store.SetFaultInjector(nil)
	if !race.claimed || race.err != nil {
		t.Fatalf("competing claim before the in-lease claim: claimed=%t err=%v", race.claimed, race.err)
	}
	// Recovery reconciles the winner's row through the supervisor; this
	// fixture's queue holds none it can match, so its answer stays unknown.
	causeassert.Reject(t, "losing submitter", err, task.ErrAlreadySubmitted)
	if !errors.Is(err, queueprotocol.ErrUnknown) {
		t.Fatalf("losing submitter = %v; want recovery of the winner's submission, not the lost claim", err)
	}
	if _, receiptErr := f.operation.Receipt(t.Context()); !task.RecordAbsent(receiptErr) || f.adds.Load() != 0 {
		t.Fatalf("losing submitter added %d rows, receipt error %v; want none", f.adds.Load(), receiptErr)
	}
}

func SubmissionLostClaimPreservesLeaseCleanup(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "clean", true: "close_fault"}[fail], func(t *testing.T) {
			f := newWorkspaceSubmissionFixture(t, bind)
			lease := &admissionsupervisorfixture.SubmissionLease{FailClose: fail}
			request := f.operation.Request()
			options := bind(workspacecase.Inputs{
				InitialSupervisorExecutable: request.Supervisor.ClientExecutable,
				SupervisorOptions: pueue.Options{
					ControlOwnerExecutable: request.WorkerExecutable, Environment: os.Environ(), Observer: lease.Observe,
				},
			})
			race := &claimGuardFirst{}
			f.store.SetFaultInjector(race)
			t.Cleanup(func() { f.store.SetFaultInjector(nil) })
			err := workspacesubmission.SubmitOperation(pueue.WithControlLease(t.Context(), lease), f.store, f.operation, options)
			f.store.SetFaultInjector(nil)
			if !race.claimed || race.err != nil {
				t.Fatalf("competing claim=%t err=%v: submission=%v", race.claimed, race.err, err)
			}
			lease.RequireRefusedAdd(t, err)
			if !fail && !errors.Is(err, queueprotocol.ErrUnknown) {
				t.Errorf("clean lost claim did not recover the winner: %v", err)
			}
			if err = workspacesubmission.SubmitOperation(t.Context(), f.store, f.operation, f.options); !errors.Is(err, queueprotocol.ErrUnknown) {
				t.Fatalf("recover claimed guard on retry: %v", err)
			}
			if _, receiptErr := f.operation.Receipt(t.Context()); !task.RecordAbsent(receiptErr) || f.adds.Load() != 0 {
				t.Fatalf("losing submitter added %d rows, receipt error %v", f.adds.Load(), receiptErr)
			}
		})
	}
}
