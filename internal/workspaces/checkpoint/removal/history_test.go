package removal

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint"
	removalhead "github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/internal/removal"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/qualification"
	checkpointdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/checkpointtest"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/operationtest"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	checkpointfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operationfiles"
)

// Predecessor dispositions of a two-attempt removal history. Only a stored
// unavailable receipt lets a later attempt register.
const (
	priorUnavailable     = checkpointcontract.CheckpointUnavailable
	priorReceiptMissing  = "missing"
	priorRemoved         = checkpointcontract.CheckpointRemoved
	priorNothingToRemove = checkpointcontract.CheckpointNothingToRemove
)

var (
	priorRemovalID = strings.Repeat("2", 32)
	headRemovalID  = strings.Repeat("3", 32)
)

// removalHistory is a qualified ordinary checkpoint with a predecessor removal
// attempt and a registered head attempt.
type removalHistory struct {
	store      *taskdir.Store
	original   *workspaceoperation.Operation
	head       *workspaceoperation.Operation
	attempt    checkpointcontract.CheckpointRemovalReference
	operations []string
}

// newRemovalHistory stores prior as the first attempt's disposition through
// the production finalizer, then registers a receipt-less head attempt.
func newRemovalHistory(t *testing.T, prior string, headDeadline time.Time) removalHistory {
	t.Helper()
	store := checkpointtest.NewStore(t)
	original := checkpointtest.QualifiedOrdinary(t, store, prior != priorNothingToRemove)
	deadline := time.Now().Add(time.Hour)
	if prior == priorUnavailable {
		deadline = time.Now().Add(-time.Second)
	}
	first := checkpointtest.OpenRemoval(t, store, original, priorRemovalID, deadline)
	checkpointtest.RegisterRemoval(t, original, first, 0)
	if prior == priorRemoved || prior == priorNothingToRemove {
		checkpointtest.CloseLifetime(t, store, first, checkpointtest.Native, func() { checkpointtest.RecordWork(t, first, nil) })
	}
	if prior != priorReceiptMissing {
		if err := qualification.FinalizeCheckpoint(t.Context(), store, first); err != nil {
			t.Fatal(err)
		}
	}
	head := checkpointtest.OpenRemoval(t, store, original, headRemovalID, headDeadline)
	attempt := checkpointtest.RegisterRemoval(t, original, head, 1)
	operations, err := store.WorkspaceOperationIDs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return removalHistory{store: store, original: original, head: head, attempt: attempt, operations: operations}
}

// requireRemovalHeadUntouched asserts that no reader or refused action
// fenced, qualified or submitted the head attempt.
func requireRemovalHeadUntouched(t *testing.T, original, head *workspaceoperation.Operation, attempt checkpointcontract.CheckpointRemovalReference) {
	t.Helper()
	if _, err := head.ReadLifetimeUnlaunchedContext(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("head lifetime was fenced: %v", err)
	}
	if _, err := original.CheckpointRemovalReceipt(t.Context(), attempt); !task.RecordAbsent(err) {
		t.Fatalf("head received a removal receipt: %v", err)
	}
	if _, err := head.Receipt(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("head was submitted: %v", err)
	}
}

func (h removalHistory) requireHeadUntouched(t *testing.T) {
	t.Helper()
	requireRemovalHeadUntouched(t, h.original, h.head, h.attempt)
}

// requireNoNewRemoval asserts the history still has its two registered
// attempts and the store gained no removal request.
func (h removalHistory) requireNoNewRemoval(t *testing.T) {
	t.Helper()
	attempts, err := h.original.CheckpointRemovalAttempts(t.Context())
	if err != nil || len(attempts) != 2 || attempts[1] != h.attempt {
		t.Fatalf("attempts = %+v, %v; want the same two", attempts, err)
	}
	if ids, idsErr := h.store.WorkspaceOperationIDs(t.Context()); idsErr != nil || len(ids) != len(h.operations) {
		t.Fatalf("operations = %v, %v; want no new removal request", ids, idsErr)
	}
}

// requireReadersFault pairs metadata description, listing and observation
// over one history; none may return partial data.
func (h removalHistory) requireReadersFault(t *testing.T, cause error) {
	t.Helper()
	id := h.original.Request().OperationID
	described, err := checkpointdescription.DescribeLoadedCheckpoint(t.Context(), h.original)
	checkpointtest.RequireConcreteFault(t, "describe", err, cause)
	page, cursor, err := checkpointdescription.ListCheckpoints(t.Context(), h.store, "", 10)
	checkpointtest.RequireConcreteFault(t, "list", err, cause)
	if page != nil || cursor != "" {
		t.Fatalf("list returned partial data %+v, cursor %q", page, cursor)
	}
	observed, err := checkpoint.ObserveCheckpoint(t.Context(), h.store, wssubmission.OperationOptions{Runtime: operationtest.UnavailableRuntime{}}, id)
	checkpointtest.RequireConcreteFault(t, "observe", err, cause)
	if described.ID != "" || observed.ID != "" {
		t.Fatalf("faulted readers returned descriptions %+v, %+v", described, observed)
	}
}

// requireBeginFault asserts the action keeps its authorized head
// acknowledgement with the fault and registers or submits nothing.
func (h removalHistory) requireBeginFault(t *testing.T, cause error) {
	t.Helper()
	deps := wssubmission.OperationOptions{Runtime: operationtest.UnavailableRuntime{}}
	ack, err := BeginCheckpointRemoval(t.Context(), h.store, deps, h.original.Request().OperationID, time.Minute)
	checkpointtest.RequireConcreteFault(t, "begin", err, cause)
	if !ack.Authorized() || ack.OperationID() != h.attempt.OperationID {
		t.Fatalf("begin acknowledgement = %+v; want the authorized head %s", ack, h.attempt.OperationID)
	}
	h.requireNoNewRemoval(t)
	h.requireHeadUntouched(t)
}

func TestCheckpointRemovalHistoryFaultsEveryReaderAndAction(t *testing.T) {
	for _, prior := range []string{priorReceiptMissing, priorRemoved, priorNothingToRemove} {
		t.Run(prior, func(t *testing.T) {
			history := newRemovalHistory(t, prior, time.Now().Add(-time.Second))
			history.requireReadersFault(t, task.ErrEvidenceFault)
			history.requireHeadUntouched(t)
			history.requireBeginFault(t, task.ErrEvidenceFault)
		})
	}
}

func TestCheckpointRemovalHistoryAuthenticatesEveryRequestBeforeRankingHead(t *testing.T) {
	cases := map[string]struct {
		corrupt func(*testing.T, *taskdir.Store) []byte
		cause   error
	}{
		"malformed": {func(*testing.T, *taskdir.Store) []byte { return []byte("{") }, nil},
		"foreign": {func(t *testing.T, store *taskdir.Store) []byte {
			foreign := usecontract.Subject{Kind: usecontract.SubjectOperation, ID: strings.Repeat("1", 32), SHA256: taskdigest.ComputeSHA256([]byte("foreign"))}
			request := checkpointfixture.CheckpointOperationRequest(store, priorRemovalID, workspace.OperationCheckpointRemove, "", foreign, nil, time.Now().Add(time.Hour))
			data, err := controlrecord.MarshalCanonical(request)
			if err != nil {
				t.Fatal(err)
			}
			return data
		}, taskfault.ErrIdentityMismatch},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			history := newRemovalHistory(t, priorUnavailable, time.Now().Add(-time.Second))
			operationfiles.WriteOperationFile(t, history.store, priorRemovalID, "request.json", test.corrupt(t, history.store))
			// Metadata reads records only and never loads a removal request.
			if described, err := checkpointdescription.DescribeLoadedCheckpoint(t.Context(), history.original); err != nil || described.Removal == nil || described.Removal.Attempts != 2 {
				t.Fatalf("metadata over a valid prefix = %+v, %v", described, err)
			}
			ack, err := BeginCheckpointRemoval(t.Context(), history.store, wssubmission.OperationOptions{Runtime: operationtest.UnavailableRuntime{}}, history.original.Request().OperationID, time.Minute)
			if err == nil || wspending.PendingError(err) || task.RecordAbsent(err) || (test.cause != nil && !errors.Is(err, test.cause)) ||
				!ack.Authorized() || ack.OperationID() != history.attempt.OperationID {
				t.Fatalf("begin over an unauthenticated predecessor = %+v, %v", ack, err)
			}
			history.requireNoNewRemoval(t)
			history.requireHeadUntouched(t)
		})
	}
}

// TestCheckpointRemovalHistoryAcceptsUnavailablePrefix keeps the legitimate
// histories readable: metadata writes nothing even for an expired head, and
// an unfinished head stays pending without becoming a success.
func TestCheckpointRemovalHistoryAcceptsUnavailablePrefix(t *testing.T) {
	cases := map[string]struct {
		prior    string
		deadline time.Duration
		attempts uint64
	}{
		"sole pending head":         {"", time.Hour, 1},
		"pending head after prefix": {priorUnavailable, time.Hour, 2},
		"expired head after prefix": {priorUnavailable, -time.Second, 2},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			store, original, head, attempt := pendingRemovalHistory(t, test.prior, time.Now().Add(test.deadline))
			page, cursor, err := checkpointdescription.ListCheckpoints(t.Context(), store, "", 10)
			if err != nil || cursor != "" || len(page) != 1 || page[0].Usable || page[0].Removal == nil ||
				page[0].Removal.State != checkpointdescription.CheckpointPending || page[0].Removal.Attempts != test.attempts {
				t.Fatalf("listed history = %+v, %q, %v", page, cursor, err)
			}
			requireRemovalHeadUntouched(t, original, head, attempt)
			if test.deadline < 0 {
				return
			}
			reconciled, err := removalhead.Reconcile(t.Context(), store, original, wssubmission.OperationOptions{Runtime: operationtest.UnavailableRuntime{}})
			if !errors.Is(err, workspace.ErrPending) || reconciled.Receipt != nil || reconciled.Attempt != attempt {
				t.Fatalf("unfinished head = %+v, %v; want pending", reconciled, err)
			}
			if _, err = original.CheckpointRemovalReceipt(t.Context(), attempt); !task.RecordAbsent(err) {
				t.Fatalf("unfinished head was qualified: %v", err)
			}
		})
	}
}

// pendingRemovalHistory registers a receipt-less head, after an unavailable
// predecessor when prior names one.
func pendingRemovalHistory(t *testing.T, prior string, deadline time.Time) (*taskdir.Store, *workspaceoperation.Operation, *workspaceoperation.Operation, checkpointcontract.CheckpointRemovalReference) {
	t.Helper()
	if prior != "" {
		history := newRemovalHistory(t, prior, deadline)
		return history.store, history.original, history.head, history.attempt
	}
	store := checkpointtest.NewStore(t)
	original := checkpointtest.QualifiedOrdinary(t, store, true)
	head := checkpointtest.OpenRemoval(t, store, original, headRemovalID, deadline)
	return store, original, head, checkpointtest.RegisterRemoval(t, original, head, 0)
}

func TestCheckpointRemovalHistoryAcceptsSuccessfulHeadAfterPrefix(t *testing.T) {
	history := newRemovalHistory(t, priorUnavailable, time.Now().Add(time.Hour))
	checkpointtest.CloseLifetime(t, history.store, history.head, checkpointtest.Native, func() { checkpointtest.RecordWork(t, history.head, nil) })
	if err := qualification.FinalizeCheckpoint(t.Context(), history.store, history.head); err != nil {
		t.Fatal(err)
	}
	page, _, err := checkpointdescription.ListCheckpoints(t.Context(), history.store, "", 10)
	if err != nil || len(page) != 1 || page[0].Removal == nil || page[0].Removal.State != checkpointcontract.CheckpointRemoved || page[0].Removal.Attempts != 2 {
		t.Fatalf("listed removed history = %+v, %v", page, err)
	}
	head, err := removalhead.Reconcile(t.Context(), history.store, history.original, wssubmission.OperationOptions{})
	if err != nil || head.Receipt == nil || head.Receipt.Status != checkpointcontract.CheckpointRemoved {
		t.Fatalf("reconciled removed history = %+v, %v", head, err)
	}
}

func TestCheckpointRemovalHistoryKeepsCorruptPriorReceiptConcrete(t *testing.T) {
	history := newRemovalHistory(t, priorUnavailable, time.Now().Add(-time.Second))
	operationfiles.WriteOperationFile(t, history.store, history.original.Request().OperationID, "removal-receipt-00000000000000000001.json", []byte("{"))
	// The journal's decode fault is kept whole, never reclassified as absent.
	if _, err := checkpointdescription.DescribeLoadedCheckpoint(t.Context(), history.original); task.RecordAbsent(err) {
		t.Fatalf("corrupt predecessor receipt = %v, want the decode fault", err)
	}
	history.requireReadersFault(t, task.ErrEvidenceFault)
	history.requireBeginFault(t, task.ErrEvidenceFault)
}

func TestCheckpointRemovalHistoryReadersKeepCancellation(t *testing.T) {
	history := newRemovalHistory(t, priorUnavailable, time.Now().Add(-time.Second))
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := checkpointdescription.DescribeLoadedCheckpoint(cancelled, history.original)
	checkpointtest.RequireConcreteFault(t, "cancelled describe", err, context.Canceled)
	page, cursor, err := checkpointdescription.ListCheckpoints(cancelled, history.store, "", 10)
	checkpointtest.RequireConcreteFault(t, "cancelled list", err, context.Canceled)
	if page != nil || cursor != "" {
		t.Fatalf("cancelled list returned %+v, %q", page, cursor)
	}
	history.requireHeadUntouched(t)
}

// TestObservePendingCreationJoinsHistoryFault reads a managed creation whose
// helper is unfinished, so observation skips removal reconciliation; the
// description's own history check must still join the fault.
func TestObservePendingCreationJoinsHistoryFault(t *testing.T) {
	store := checkpointtest.NewStore(t)
	selection := workspace.CheckpointSelection{Kind: workspace.CheckpointManaged}
	original := checkpointtest.OpenCreation(t, store, strings.Repeat("1", 32), strings.Repeat("b", 32), selection, time.Now().Add(time.Hour))
	first := checkpointtest.OpenRemoval(t, store, original, priorRemovalID, time.Now().Add(time.Hour))
	checkpointtest.RegisterRemoval(t, original, first, 0)
	head := checkpointtest.OpenRemoval(t, store, original, headRemovalID, time.Now().Add(-time.Second))
	attempt := checkpointtest.RegisterRemoval(t, original, head, 1)
	described, err := checkpoint.ObserveCheckpoint(t.Context(), store, wssubmission.OperationOptions{Runtime: operationtest.UnavailableRuntime{}}, original.Request().OperationID)
	if !errors.Is(err, workspace.ErrPending) || !errors.Is(err, task.ErrEvidenceFault) || wspending.PendingError(err) || described.ID != "" {
		t.Fatalf("pending creation with invalid history = %+v, %v; want both causes", described, err)
	}
	requireRemovalHeadUntouched(t, original, head, attempt)
}
