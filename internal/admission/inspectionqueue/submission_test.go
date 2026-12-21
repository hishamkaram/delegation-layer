package inspectionqueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/internal/queuefixture"
	admissionstagefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	admissionsupervisorfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/supervisorfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorstaged "github.com/hishamkaram/delegation-layer/internal/supervisor/staged"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"golang.org/x/sys/unix"
)

func TestSubmitInspectionOnceUsesConcurrentAddReceiptWithoutQueueSnapshot(t *testing.T) {
	f := queuefixture.NewSubmission(t)
	store, supervisor, statusCalls, operation, runner := f.Store, f.Supervisor, f.StatusCalls, f.Operation, f.Runner
	ctx, cancel := context.WithTimeout(t.Context(), inspectioncontract.AdmissionTimeout)
	defer cancel()

	queuefixture.RequireReady(t, store, supervisor, ctx)
	if _, err := SubmitOnce(ctx, operation, supervisor, runner, store.Root, admissionstagefixture.DiscardStageCleanup); err != nil {
		t.Fatal(err)
	}
	receipt, err := operation.ReceiptContext(ctx)
	if err != nil || receipt.NumericTaskID == nil || *receipt.NumericTaskID != 9 {
		t.Fatalf("concurrent inspection receipt = %+v err=%v", receipt, err)
	}
	if calls := statusCalls.Load(); calls != 0 {
		t.Fatalf("concurrent submission made %d queue-wide status calls", calls)
	}
}

// The submission gate proves the private supervisor authority before the
// create-once submission guard is claimed or any queue row is added. When
// that proof fails, admission returns the gate's uncertainty with no guard,
// no receipt and no observation state, so the retry repeats the proof and
// then submits.
func TestInspectionAdmissionPropagatesTheGateThatCannotProve(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a superuser opens an unreadable directory, so its barrier cannot be failed natively")
	}
	f := queuefixture.NewSubmission(t)
	ctx, cancel := context.WithTimeout(t.Context(), inspectioncontract.AdmissionTimeout)
	defer cancel()
	queuefixture.RequireReady(t, f.Store, f.Supervisor, ctx)
	guard := filepath.Join(f.Store.Root, "inspections", f.Operation.Request().IdentityID(), "submission.json")

	private := filepath.Join(f.Store.Root, ".supervisor")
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
	state, err := SubmitOnce(ctx, f.Operation, f.Supervisor, f.Runner, f.Store.Root, admissionstagefixture.DiscardStageCleanup)
	restore()
	if !errors.Is(err, prooferr.ErrUncertainDurability) || state != (Submission{}) {
		t.Fatalf("submission over an unprovable gate = %+v, %v; want uncertain durability and no observation state", state, err)
	}
	if supervisorstaged.PendingInspectionCommand(err) != nil {
		t.Fatalf("gate refusal before add carries a pending command: %v", err)
	}
	if _, statErr := os.Lstat(guard); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("gate refusal claimed the submission guard: %v", statErr)
	}
	if _, receiptErr := f.Operation.ReceiptContext(ctx); !task.RecordAbsent(receiptErr) {
		t.Fatalf("gate refusal committed a receipt: %v", receiptErr)
	}

	if _, err = SubmitOnce(ctx, f.Operation, f.Supervisor, f.Runner, f.Store.Root, admissionstagefixture.DiscardStageCleanup); err != nil {
		t.Fatalf("submission retry after the gate proves: %v", err)
	}
	if _, statErr := os.Lstat(guard); statErr != nil {
		t.Fatalf("retry did not claim the submission guard: %v", statErr)
	}
	receipt, err := f.Operation.ReceiptContext(ctx)
	if err != nil || receipt.NumericTaskID == nil || *receipt.NumericTaskID != 9 {
		t.Fatalf("retry receipt = %+v, %v; want the added queue row 9", receipt, err)
	}
}

// competingClaim counts exclusive acquisitions of the inspection operation
// lock and, just before the claimAt-th, claims the submission guard through
// a second handle, as a concurrent submitter would.
type competingClaim struct {
	faultfixture.BaseFaultInjector
	claimAt  int
	acquired int
	claim    func() error
	claimed  bool
	err      error
}

func (*competingClaim) OnLockFileBarrier(string) error      { return nil }
func (*competingClaim) OnLockParentDirBarrier(string) error { return nil }

func (f *competingClaim) OnFlock(path string, operation int) error {
	if filepath.Base(path) != ".operation.lock" || operation&unix.LOCK_EX == 0 || f.claim == nil {
		return nil
	}
	f.acquired++
	if f.acquired == f.claimAt && !f.claimed {
		f.claimed = true
		claim := f.claim
		f.claim = nil
		f.err = claim()
	}
	return nil
}

func installCompetingClaim(ctx context.Context, t *testing.T, f queuefixture.Submission) *competingClaim {
	t.Helper()
	counter := &competingClaim{claim: func() error { return nil }, claimAt: -1}
	f.Store.SetFaultInjector(counter)
	if _, err := f.Operation.SubmissionClaimedContext(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.Operation.CheckLaunchPermission(ctx); err != nil {
		t.Fatal(err)
	}
	f.Store.SetFaultInjector(nil)

	competitor, err := inspectionop.LoadOperationContext(ctx, f.Store, f.Operation.Request().IdentityID())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := competitor.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	race := &competingClaim{claimAt: counter.acquired + 1, claim: func() error {
		_, claimErr := competitor.ClaimSubmissionContext(ctx, time.Now())
		return claimErr
	}}
	f.Store.SetFaultInjector(race)
	t.Cleanup(func() { f.Store.SetFaultInjector(nil) })
	return race
}

// A submitter that finds the guard unclaimed can still lose it to a
// concurrent submitter before its own claim under the supervisor lease. The
// create-once claim then refuses it, and admission only observes: no queue
// row is added and no receipt is committed by the loser.
func TestInspectionAdmissionObservesAGuardClaimedAfterItsCheck(t *testing.T) {
	f := queuefixture.NewSubmission(t)
	ctx, cancel := context.WithTimeout(t.Context(), inspectioncontract.AdmissionTimeout)
	defer cancel()
	queuefixture.RequireReady(t, f.Store, f.Supervisor, ctx)
	race := installCompetingClaim(ctx, t, f)
	state, err := SubmitOnce(ctx, f.Operation, f.Supervisor, f.Runner, f.Store.Root, admissionstagefixture.DiscardStageCleanup)
	f.Store.SetFaultInjector(nil)
	if !race.claimed || race.err != nil {
		t.Fatalf("competing claim before the in-lease claim: claimed=%t err=%v", race.claimed, race.err)
	}
	if err != nil || state != (Submission{}) {
		t.Fatalf("losing submitter = %+v, %v; want observation only", state, err)
	}
	if _, receiptErr := f.Operation.ReceiptContext(ctx); !task.RecordAbsent(receiptErr) {
		t.Fatalf("losing submitter added a row and committed its receipt: %v", receiptErr)
	}
}

func TestInspectionAdmissionLostClaimPreservesLeaseCleanup(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "clean", true: "close_fault"}[fail], func(t *testing.T) {
			f := queuefixture.NewSubmission(t)
			ctx, cancel := context.WithTimeout(t.Context(), inspectioncontract.AdmissionTimeout)
			defer cancel()
			queuefixture.RequireReady(t, f.Store, f.Supervisor, ctx)
			lease := &admissionsupervisorfixture.SubmissionLease{FailClose: fail}
			supervisor := f.ClaimClient(t, lease)
			race := installCompetingClaim(ctx, t, f)
			submit := func() (Submission, error) {
				return SubmitOnce(pueue.WithControlLease(ctx, lease), f.Operation, supervisor, f.Runner, f.Store.Root, admissionstagefixture.DiscardStageCleanup)
			}
			state, err := submit()
			f.Store.SetFaultInjector(nil)
			if !race.claimed || race.err != nil || state != (Submission{}) {
				t.Fatalf("competing claim=%t err=%v: state=%+v submission=%v", race.claimed, race.err, state, err)
			}
			if !fail && err != nil {
				t.Errorf("clean lost claim: %v", err)
			}
			if retry, retryErr := submit(); retryErr != nil || retry != (Submission{}) {
				t.Fatalf("observe claimed guard on retry: state=%+v err=%v", retry, retryErr)
			}
			lease.RequireRefusedAdd(t, err)
			if _, receiptErr := f.Operation.ReceiptContext(ctx); !task.RecordAbsent(receiptErr) {
				t.Fatalf("losing submitter committed a receipt: %v", receiptErr)
			}
		})
	}
}

// refuseSubmissionGuardWrite fails writing the stage of the submission guard
// once, before anything is linked.
type refuseSubmissionGuardWrite struct {
	faultfixture.BaseFaultInjector
	failure error
	refused bool
}

func (f *refuseSubmissionGuardWrite) OnStageWrite(destPath string, data []byte) (int, error) {
	if filepath.Base(destPath) == "submission.json" && !f.refused {
		f.refused = true
		return 0, f.failure
	}
	return len(data), nil
}

// A definite refusal before the claim, here a supervisor whose configuration
// changed under its binding, submitted nothing: admission returns it with no
// observation state instead of polling a row that never exists to expiry, and
// the retry against the restored supervisor claims and submits.
func TestInspectionAdmissionReturnsARefusalBeforeTheClaim(t *testing.T) {
	f := queuefixture.NewSubmission(t)
	ctx, cancel := context.WithTimeout(t.Context(), inspectioncontract.AdmissionTimeout)
	defer cancel()
	queuefixture.RequireReady(t, f.Store, f.Supervisor, ctx)
	config := f.Supervisor.Binding().ConfigPath
	original, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	restore := func() {
		if writeErr := os.WriteFile(config, original, 0o600); writeErr != nil {
			t.Errorf("restore supervisor configuration: %v", writeErr)
		}
	}
	t.Cleanup(restore)
	if err = os.WriteFile(config, append(slices.Clone(original), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	state, err := SubmitOnce(ctx, f.Operation, f.Supervisor, f.Runner, f.Store.Root, admissionstagefixture.DiscardStageCleanup)
	restore()
	if !errors.Is(err, queueprotocol.ErrBinding) || state != (Submission{}) || supervisorstaged.PendingInspectionCommand(err) != nil {
		t.Fatalf("submission refused before its claim = %+v, %v; want the binding refusal and no observation state", state, err)
	}
	if claimed, claimErr := f.Operation.SubmissionClaimedContext(ctx); claimed || claimErr != nil {
		t.Fatalf("refusal before the claim left the guard claimed=%t: %v", claimed, claimErr)
	}
	if _, err = SubmitOnce(ctx, f.Operation, f.Supervisor, f.Runner, f.Store.Root, admissionstagefixture.DiscardStageCleanup); err != nil {
		t.Fatalf("submission retry against the restored supervisor: %v", err)
	}
	receipt, err := f.Operation.ReceiptContext(ctx)
	if err != nil || receipt.NumericTaskID == nil || *receipt.NumericTaskID != 9 {
		t.Fatalf("retry receipt = %+v, %v; want the added queue row 9", receipt, err)
	}
}

// A claim that fails after the gate proved, for any reason but an earlier
// claim, submitted nothing: admission returns that failure with no
// observation state rather than observing a row that never exists, and the
// retry claims and submits.
func TestInspectionAdmissionReturnsAFailedClaim(t *testing.T) {
	f := queuefixture.NewSubmission(t)
	ctx, cancel := context.WithTimeout(t.Context(), inspectioncontract.AdmissionTimeout)
	defer cancel()
	queuefixture.RequireReady(t, f.Store, f.Supervisor, ctx)
	fault := &refuseSubmissionGuardWrite{failure: errors.New("injected guard write failure")}
	f.Store.SetFaultInjector(fault)
	t.Cleanup(func() { f.Store.SetFaultInjector(nil) })
	state, err := SubmitOnce(ctx, f.Operation, f.Supervisor, f.Runner, f.Store.Root, admissionstagefixture.DiscardStageCleanup)
	f.Store.SetFaultInjector(nil)
	if !fault.refused || !errors.Is(err, fault.failure) || errors.Is(err, prooferr.ErrUncertainDurability) || state != (Submission{}) {
		t.Fatalf("submission over a failed claim = %+v, %v (refused=%t); want the claim failure", state, err, fault.refused)
	}
	if claimed, claimErr := f.Operation.SubmissionClaimedContext(ctx); claimed || claimErr != nil {
		t.Fatalf("failed claim left the guard claimed=%t: %v", claimed, claimErr)
	}
	if _, receiptErr := f.Operation.ReceiptContext(ctx); !task.RecordAbsent(receiptErr) {
		t.Fatalf("failed claim committed a receipt: %v", receiptErr)
	}
	if _, err = SubmitOnce(ctx, f.Operation, f.Supervisor, f.Runner, f.Store.Root, admissionstagefixture.DiscardStageCleanup); err != nil {
		t.Fatalf("submission retry after the failed claim: %v", err)
	}
	receipt, err := f.Operation.ReceiptContext(ctx)
	if err != nil || receipt.NumericTaskID == nil || *receipt.NumericTaskID != 9 {
		t.Fatalf("retry receipt = %+v, %v; want the added queue row 9", receipt, err)
	}
}

type receiptPostLinkFault struct{ faultfixture.BaseFaultInjector }

func (f *receiptPostLinkFault) OnPostLinkDirBarrier(path string) error {
	if filepath.Base(path) == "receipt.json" {
		return errors.New("injected receipt post-link barrier failure")
	}
	return nil
}

// A queue row the commit matched is still no admission authority when its
// receipt could not be proven: admission returns that uncertainty rather than
// the matched observation, and the receipt it reports is not proven.
func TestInspectionAdmissionPropagatesAnUnprovenReceiptCommit(t *testing.T) {
	f := queuefixture.NewSubmission(t)
	ctx, cancel := context.WithTimeout(t.Context(), inspectioncontract.AdmissionTimeout)
	defer cancel()
	queuefixture.RequireReady(t, f.Store, f.Supervisor, ctx)

	f.Store.SetFaultInjector(&receiptPostLinkFault{})
	t.Cleanup(func() { f.Store.SetFaultInjector(nil) })
	state, err := SubmitOnce(ctx, f.Operation, f.Supervisor, f.Runner, f.Store.Root, admissionstagefixture.DiscardStageCleanup)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || state != (Submission{}) {
		t.Fatalf("submission with an unproven receipt = %+v, %v; want uncertain durability and no observation state", state, err)
	}
}
