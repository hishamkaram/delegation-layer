package observation

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/internal/publicationfixture"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/queuefixture"
	admissioneventfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/eventfixture"
	admissionstagefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"golang.org/x/sys/unix"
)

type inspectionSubmissionCommands struct {
	adds, enqueues atomic.Int32
	enqueueID      string
}

func (c *inspectionSubmissionCommands) observe(event queueprotocol.CommandEvent) {
	if event.Stage != "entry" || slices.Contains(event.Argv, "--help") {
		return
	}
	if slices.Contains(event.Argv, "add") {
		c.adds.Add(1)
	}
	if slices.Contains(event.Argv, "enqueue") && slices.Contains(event.Argv, c.enqueueID) {
		c.enqueues.Add(1)
	}
}

func TestInspectionSubmissionKeepsMatchedJournalFault(t *testing.T) {
	for name, scenario := range map[string]publicationfixture.Failure{
		"receipt-refusal":      {Record: "receipt.json", LinkErr: unix.EIO},
		"receipt":              {Record: "receipt.json"},
		"receipt-with-cleanup": {Record: "receipt.json", Cleanup: true},
		"launch-recheck":       {Record: "receipt.json", After: true},
	} {
		t.Run(name, func(t *testing.T) {
			fault := scenario.Inject()
			commands := inspectionSubmissionCommands{enqueueID: "9"}
			f := queuefixture.NewObservedSubmission(t, commands.observe)
			ctx, cancel := context.WithDeadline(t.Context(), f.Operation.Deadline())
			defer cancel()
			queuefixture.RequireReady(t, f.Store, f.Supervisor, ctx)
			f.Store.SetFaultInjector(fault)
			t.Cleanup(func() { f.Store.SetFaultInjector(nil) })
			_, err := inspectionqueue.SubmitOnce(ctx, f.Operation, f.Supervisor, f.Runner, f.Store.Root, admissionstagefixture.DiscardStageCleanup)
			if commands.adds.Load() != 1 || commands.enqueues.Load() != 0 {
				t.Errorf("first submission: adds=%d enqueues=%d err=%v", commands.adds.Load(), commands.enqueues.Load(), err)
			}
			id := f.Operation.Request().IdentityID()
			fault.CheckRelease(t, ctx, f.Operation, err)
			f.Store.SetFaultInjector(nil)
			retryMatchedInspectionSubmission(t, ctx, f, id, scenario.LinkErr != nil)
			if commands.adds.Load() != 1 || commands.enqueues.Load() != 1 {
				t.Errorf("after retry: adds=%d enqueues=%d", commands.adds.Load(), commands.enqueues.Load())
			}
		})
	}
}

func retryMatchedInspectionSubmission(t *testing.T, ctx context.Context, f queuefixture.Submission, id string, missing bool) {
	t.Helper()
	retry, err := inspectionop.LoadOperationContext(ctx, f.Store, id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := retry.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	identity, err := inspectionqueue.InspectionIdentityContext(ctx, retry)
	if err != nil || missing != (identity.NumericTaskID == nil) || identity.NumericTaskID != nil && *identity.NumericTaskID != 9 {
		t.Fatalf("retry receipt = %+v, %v", identity, err)
	}
	label := identity.Label()
	job := queuestatus.Job{ID: 9, Group: identity.Group(), Label: &label}
	admissioneventfixture.WriteTerminalEventStatus(t, f.Store, job, map[string]any{"Stashed": map[string]any{"enqueue_at": nil}})
	if _, err = inspectionqueue.SubmitOnce(ctx, retry, f.Supervisor, f.Runner, f.Store.Root, admissionstagefixture.DiscardStageCleanup); err != nil {
		t.Fatalf("retry submission: %v", err)
	}
	facts, terminal, err := pollInspectionStatus(ctx, retry, f.Supervisor, &identity, admissionstagefixture.DiscardStageCleanup)
	if err != nil || terminal || facts != nil {
		t.Fatalf("reconcile submission: facts=%s terminal=%t err=%v", facts, terminal, err)
	}
	receipt, err := retry.ReceiptContext(ctx)
	if err != nil || receipt.NumericTaskID == nil || *receipt.NumericTaskID != 9 {
		t.Fatalf("reconciled receipt = %+v, %v", receipt, err)
	}
}
