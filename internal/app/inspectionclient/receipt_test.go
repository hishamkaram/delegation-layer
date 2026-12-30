package inspectionclient_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"sync/atomic"
	"testing"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionclient"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionresult"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workerstart"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	taskreceiptwait "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/receiptwait"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// receiptProofAbsenceFault fails every directory proof with an ENOENT cause,
// as a proof of a present receipt does when its directory entry is gone.
type receiptProofAbsenceFault struct {
	faultfixture.BaseFaultInjector
	calls int
}

func (f *receiptProofAbsenceFault) OnDirBarrier(path string) error {
	f.calls++
	return &fs.PathError{Op: "open", Path: path, Err: os.ErrNotExist}
}

// A failed proof of a present receipt is uncertain durability, not an absent
// receipt: the managed worker returns it at once instead of polling until
// admission expiry, keeps that class through its sanitized stage failure,
// and resumes from the same receipt once the proof succeeds.
func TestResumeManagedInspectionWorkerReturnsUnprovenReceipt(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	bound, _, _ := runtimefixture.NewUncertainGroupSupervisorWithConfig(t, store.RootID, supervisorroot.ConfigPath(store.Root))
	operation := pollfixture.NewInspectionPollTestOperation(t, store, bound)
	ctx, cancel := context.WithDeadline(t.Context(), operation.Deadline())
	defer cancel()
	if err := operation.RecordReceiptContext(ctx, 7); err != nil {
		t.Fatal(err)
	}
	options := pueue.Options{Observer: func(event queueprotocol.CommandEvent) {
		t.Fatalf("receipt resume launched a Pueue command: %+v", event)
	}}

	fault := &receiptProofAbsenceFault{}
	store.SetFaultInjector(fault)
	unproven, cancelUnproven := context.WithTimeout(ctx, hanglimit.Duration)
	client, identity, err := inspectionclient.Resume(unproven, operation, operation.Request().Binding.Supervisor, options)
	cancelUnproven()
	store.SetFaultInjector(nil)
	closeInspectionWorkerTestClient(t, client)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || client != nil || identity.NumericTaskID != nil || fault.calls == 0 {
		t.Fatalf("unproven receipt resumed or became absence: client=%v identity=%+v proofs=%d err=%v", client, identity, fault.calls, err)
	}
	staged := inspectionresult.Cause("resume-supervisor", err)
	if !errors.Is(staged, prooferr.ErrUncertainDurability) || !errors.Is(staged, admissionfailure.ErrInspectionWorkerUnavailable) {
		t.Fatalf("worker boundary dropped the durability class: %v", staged)
	}
	if got, want := inspectionresult.Public(staged).Error(), "native inspection unavailable: stage=resume-supervisor: "+prooferr.ErrUncertainDurability.Error(); got != want {
		t.Fatalf("public worker failure = %q, want %q", got, want)
	}
	if errors.Is(inspectionresult.Cause("resume-supervisor", task.ErrEvidenceFault), prooferr.ErrUncertainDurability) {
		t.Fatal("an ordinary worker failure was classified as uncertain durability")
	}

	retry, cancelRetry := context.WithTimeout(ctx, hanglimit.Duration)
	defer cancelRetry()
	client, identity, err = inspectionclient.Resume(retry, operation, operation.Request().Binding.Supervisor, options)
	if err != nil || client == nil || identity.NumericTaskID == nil || *identity.NumericTaskID != 7 {
		t.Fatalf("proven receipt did not resume: identity=%+v err=%v", identity, err)
	}
	if closeErr := client.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
}

func TestResumeSupervisedInspectionWorkerUsesReceiptWithoutQueueSnapshot(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	bound, _, _ := runtimefixture.NewUncertainGroupSupervisorWithConfig(t, store.RootID, supervisorroot.ConfigPath(store.Root))
	operation := pollfixture.NewInspectionPollTestOperation(t, store, bound)
	ctx, cancel := context.WithDeadline(t.Context(), operation.Deadline())
	defer cancel()
	if err := operation.RecordReceiptContext(ctx, 7); err != nil {
		t.Fatal(err)
	}
	client, identity, err := inspectionclient.Resume(ctx, operation, operation.Request().Binding.Supervisor, pueue.Options{
		Observer: func(event queueprotocol.CommandEvent) {
			t.Fatalf("supervised inspection launched a Pueue command: %+v", event)
		},
	})
	if err != nil || client == nil {
		t.Fatalf("supervised inspection did not consume its receipt: client=%v err=%v", client, err)
	}
	if closeErr := client.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if identity.NumericTaskID == nil || *identity.NumericTaskID != 7 || identity.RootID != store.RootID || identity.TaskID != operation.Request().TaskID {
		t.Fatalf("supervised inspection lost receipt identity: %+v", identity)
	}
}

func TestResumeManagedSupervisedInspectionWorkerWaitsForReceipt(t *testing.T) {
	fixture := workerstart.New(t, metarecord.RunnerOwnershipManaged)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()

	type resumeResult struct {
		client   *pueue.Client
		identity queueprotocol.InspectionIdentity
		err      error
	}
	var commands atomic.Int32
	started := make(chan struct{})
	done := make(chan resumeResult, 1)
	go func() {
		close(started)
		client, identity, err := inspectionclient.Resume(ctx, fixture.Operation, fixture.Operation.Request().Binding.Supervisor, pueue.Options{
			Observer: func(queueprotocol.CommandEvent) { commands.Add(1) },
		})
		done <- resumeResult{client: client, identity: identity, err: err}
	}()
	<-started

	timer := time.NewTimer(2 * taskreceiptwait.RunnerReceiptPollInterval)
	defer timer.Stop()
	select {
	case result := <-done:
		closeInspectionWorkerTestClient(t, result.client)
		t.Fatalf("managed worker invented startup before receipt publication: %+v", result)
	case <-timer.C:
	}
	if err := fixture.Operation.RecordReceiptContext(ctx, 41); err != nil {
		t.Fatal(err)
	}

	select {
	case result := <-done:
		if result.client == nil || result.err != nil {
			t.Fatalf("published receipt did not release managed worker: %+v", result)
		}
		if closeErr := result.client.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if result.identity.NumericTaskID == nil || *result.identity.NumericTaskID != 41 || result.identity.RootID != fixture.Store.RootID || result.identity.TaskID != fixture.Operation.Request().TaskID {
			t.Fatalf("managed worker did not resume the exact receipt identity: %+v", result.identity)
		}
	case <-ctx.Done():
		t.Fatalf("managed worker did not consume published receipt: %v", ctx.Err())
	}
	if got := commands.Load(); got != 0 {
		t.Fatalf("managed receipt startup issued %d Pueue commands", got)
	}
}

func closeInspectionWorkerTestClient(t *testing.T, client *pueue.Client) {
	t.Helper()
	if client == nil {
		return
	}
	if closeErr := client.Close(); closeErr != nil {
		t.Error(closeErr)
	}
}
