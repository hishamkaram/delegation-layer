package operation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/resultrecord"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// publicationFault fails the staged cleanup of the record named cleanup once,
// or with persistent on every attempt, after that record is linked, and
// refuses every link of the record named link.
type publicationFault struct {
	faultfixture.BaseFaultInjector
	cleanup    string
	link       string
	persistent bool
	failed     bool
	failures   int
}

func (f *publicationFault) OnCleanupDestination(destination, _ string) error {
	if (f.failed && !f.persistent) || filepath.Base(destination) != f.cleanup {
		return nil
	}
	f.failed = true
	f.failures++
	return errors.New("injected stage cleanup failure")
}

func (f *publicationFault) OnLink(_, destination string) error {
	if f.link != "" && filepath.Base(destination) == f.link {
		return errors.New("injected link failure")
	}
	return nil
}

func startedCompletionOperation(t *testing.T) (*taskdir.Store, *Operation) {
	t.Helper()
	store, request, binding := opfixture.New(t)
	op, err := OpenOperation(store, request, binding, time.Unix(100, 0))
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })
	permit, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())
	return store, op
}

// A completion whose result or completion record committed but left its
// staged file behind is a durable pair: it is reported as the completion's
// cleanup diagnostic, never as a failed completion, and the pair reads back.
func TestDurableCompletionReportsAPublicationCleanupFaultAsItsDiagnostic(t *testing.T) {
	for _, name := range []string{recordname.Result, recordname.Completion} {
		t.Run(name, func(t *testing.T) {
			store, op := startedCompletionOperation(t)
			fault := &publicationFault{cleanup: name}
			store.SetFaultInjector(fault)
			t.Cleanup(func() { store.SetFaultInjector(nil) })
			err := op.CompleteContext(t.Context(), contract.ResultEligible, []byte(`{"eligible":true}`), time.Unix(102, 0))
			store.SetFaultInjector(nil)
			cleanup := CompletionStageCleanup(err)
			if !fault.failed || cleanup == nil || !errors.Is(cleanup, task.ErrStageCleanup) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("completion with a %s cleanup fault = %v (cleanup failed %t); want a durable completion with its cleanup diagnostic", name, err, fault.failed)
			}
			result, completion, err := op.ReadCompletedContext(t.Context())
			opfixture.Must(t, err)
			if result.Reason != contract.ResultEligible || completion.RequestSHA256 != op.Digest() {
				t.Fatalf("durable completion = %+v, %+v", result, completion)
			}
		})
	}
}

// A committed result whose completion cannot be published, even by the
// bounded repair, is a failed completion: its cleanup fault never stands in
// for the missing completion.
func TestCompletionWhoseRepairFailsIsNotDurableDespiteACleanupFault(t *testing.T) {
	store, op := startedCompletionOperation(t)
	fault := &publicationFault{cleanup: recordname.Result, link: recordname.Completion}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	err := op.CompleteContext(t.Context(), contract.ResultEligible, []byte(`{"eligible":true}`), time.Unix(102, 0))
	store.SetFaultInjector(nil)
	if !fault.failed || err == nil || CompletionStageCleanup(err) != nil {
		t.Fatalf("completion whose repair failed = %v (cleanup failed %t); want a failed completion", err, fault.failed)
	}
	if _, _, readErr := op.ReadCompletedContext(t.Context()); !task.RecordAbsent(readErr) {
		t.Fatalf("failed completion published its completion record: %v", readErr)
	}
}

// A durable completion joined with any other fault is a failed completion:
// its cleanup diagnostic never hides that fault.
func TestDurableCompletionJoinedWithAnotherFaultIsNotDurable(t *testing.T) {
	store, op := startedCompletionOperation(t)
	fault := &publicationFault{cleanup: recordname.Completion}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	err := op.CompleteContext(t.Context(), contract.ResultEligible, []byte(`{"eligible":true}`), time.Unix(102, 0))
	store.SetFaultInjector(nil)
	if CompletionStageCleanup(err) == nil {
		t.Fatalf("completion with a cleanup fault = %v; want a durable completion", err)
	}
	if joined := errors.Join(err, prooferr.ErrUncertainDurability); CompletionStageCleanup(joined) != nil {
		t.Fatalf("durable completion joined with a failed proof = %v; want no durable completion", joined)
	}
}

// A result whose stage can never be removed is still completed: the repair
// verifies the result the first attempt committed instead of staging it
// again, so the pair is durable and only that one cleanup is reported.
func TestCompletionRepairVerifiesACommittedResultWhoseStageCannotBeRemoved(t *testing.T) {
	store, op := startedCompletionOperation(t)
	fault := &publicationFault{cleanup: recordname.Result, persistent: true}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	err := op.CompleteContext(t.Context(), contract.ResultEligible, []byte(`{"eligible":true}`), time.Unix(102, 0))
	store.SetFaultInjector(nil)
	cleanup := CompletionStageCleanup(err)
	if fault.failures != 1 || cleanup == nil || !errors.Is(cleanup, task.ErrStageCleanup) {
		t.Fatalf("completion under a persistent result stage cleanup failure = %v after %d cleanup failures; want a durable pair with one cleanup diagnostic", err, fault.failures)
	}
	result, completion, err := op.ReadCompletedContext(t.Context())
	opfixture.Must(t, err)
	if result.Reason != contract.ResultEligible || completion.RequestSHA256 != op.Digest() {
		t.Fatalf("durable completion = %+v, %+v", result, completion)
	}
}

// resultReplacingFault fails result.json's staged cleanup once, after it is
// linked, and then replaces the committed result's bytes with planted: the
// repair meets a committed result that is not the one it published.
type resultReplacingFault struct {
	faultfixture.BaseFaultInjector
	planted []byte
	failed  bool
}

func (f *resultReplacingFault) OnCleanupDestination(destination, _ string) error {
	if f.failed || filepath.Base(destination) != recordname.Result {
		return nil
	}
	f.failed = true
	if err := os.WriteFile(destination, f.planted, 0o600); err != nil {
		return err
	}
	return errors.New("injected stage cleanup failure")
}

// The repair verifies the result its first attempt committed: a committed
// result that no longer matches is not completed, so no completion record
// is published beside it.
func TestCompletionRepairWithholdsTheCompletionOfAMismatchedCommittedResult(t *testing.T) {
	store, op := startedCompletionOperation(t)
	planted, err := resultrecord.New(contract.ResultEligible, []byte(`{"eligible":false}`), op.Digest(), op.factsLimit())
	opfixture.Must(t, err)
	plantedBytes, err := controlrecord.MarshalCanonical(planted)
	opfixture.Must(t, err)
	fault := &resultReplacingFault{planted: plantedBytes}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	err = op.CompleteContext(t.Context(), contract.ResultEligible, []byte(`{"eligible":true}`), time.Unix(102, 0))
	store.SetFaultInjector(nil)
	if !fault.failed || err == nil || CompletionStageCleanup(err) != nil {
		t.Fatalf("completion over a mismatched committed result = %v (fault fired %t); want a failed completion", err, fault.failed)
	}
	if _, statErr := os.Stat(filepath.Join(store.Root, "inspections", op.Request().IdentityID(), recordname.Completion)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("completion record beside a mismatched committed result: %v", statErr)
	}
}

// resultBarrierFault fails the durability barrier after result.json is
// linked, once: the record exists but its publication is uncertain.
type resultBarrierFault struct {
	faultfixture.BaseFaultInjector
	failed bool
}

func (f *resultBarrierFault) OnPostLinkDirBarrier(destination string) error {
	if f.failed || filepath.Base(destination) != recordname.Result {
		return nil
	}
	f.failed = true
	return errors.New("injected post-link barrier failure")
}

// A result created beside an uncertain durability barrier is not confirmed:
// the completion fails rather than repairing a pair on an unproven result.
func TestCompletionDoesNotRepairAResultCreatedWithAnUncertainBarrier(t *testing.T) {
	store, op := startedCompletionOperation(t)
	fault := &resultBarrierFault{}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	err := op.CompleteContext(t.Context(), contract.ResultEligible, []byte(`{"eligible":true}`), time.Unix(102, 0))
	store.SetFaultInjector(nil)
	if !fault.failed || err == nil || CompletionStageCleanup(err) != nil {
		t.Fatalf("completion after an uncertain result barrier = %v (fault fired %t); want a failed completion", err, fault.failed)
	}
	if _, _, readErr := op.ReadCompletedContext(t.Context()); readErr == nil {
		t.Fatal("completion record was published on an unconfirmed result")
	}
}

// completionCleanupFault fails the completion record's staged cleanup once,
// after the completion has been linked: the completion is published, its
// orphaned stage is not removed.
type completionCleanupFault struct {
	faultfixture.BaseFaultInjector
	failed bool
}

func (f *completionCleanupFault) OnCleanupDestination(destination, _ string) error {
	if f.failed || filepath.Base(destination) != recordname.Completion {
		return nil
	}
	f.failed = true
	return errors.New("injected completion stage cleanup failure")
}

// A completion whose first attempt published with a failed staged cleanup is
// resolved by the repair replay, and the cleanup fault of that first attempt
// is still reported beside the repaired, durable completion.
func TestInspectionCompletionRepairKeepsTheFirstAttemptsCleanupFault(t *testing.T) {
	store, request, binding := opfixture.New(t)
	op, err := OpenOperation(store, request, binding, time.Unix(100, 0))
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })
	permit, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())

	fault := &completionCleanupFault{}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	err = op.CompleteContext(context.Background(), contract.ResultEligible, []byte(`{"eligible":true}`), time.Unix(102, 0))
	store.SetFaultInjector(nil)
	if !fault.failed || !errors.Is(err, task.ErrStageCleanup) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("repaired completion = %v (cleanup failed %t); want the first attempt's cleanup fault alone", err, fault.failed)
	}
	result, completion, err := op.ReadCompletedContext(t.Context())
	opfixture.Must(t, err)
	if result.Reason != contract.ResultEligible || completion.RequestSHA256 != op.Digest() {
		t.Fatalf("repaired completion = %+v, %+v", result, completion)
	}
}
