package usewatch

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/operationrelease"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/responseclock"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspacecase"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacecommand"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacewatch"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspacepending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/inspectionhold"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/ownerrelease"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

// These consumers once continued on any error carrying ErrPending. The use
// path reaches the production recovery of an unfinished admission helper
// without lifetime intent, whose deferred owner release fails once.

// pendingAdmissionHelperID names the admission's unexpired provision helper.
var pendingAdmissionHelperID = strings.Repeat("6", 32)

// expiredVerificationID names a different, expired verification helper.
var expiredVerificationID = strings.Repeat("7", 32)

// newPendingAdmissionUse reserves the workspace for an admission whose
// provision helper is persisted, unexpired and has no lifetime intent.
func newPendingAdmissionUse(t *testing.T) *recoveryfixture.RecoveryFixture {
	t.Helper()
	fixture, reservation := inspectionhold.Reserve(t)
	recoveryfixture.OpenSelectionOperation(t, fixture, pendingAdmissionHelperRequest(t, fixture, reservation))
	return fixture
}

func pendingAdmissionHelperRequest(t *testing.T, fixture *recoveryfixture.RecoveryFixture, reservation usecontract.Reservation) workspace.OperationRequest {
	t.Helper()
	return recoveryfixture.RecoveryOperationRequest(t, fixture, pendingAdmissionHelperID, workspace.OperationProvision, reservation.Subject)
}

// persistPendingAdmissionUse persists newPendingAdmissionUse's records in a
// parent fixture under a transient use owner; the child takes the use owner.
func persistPendingAdmissionUse(t *testing.T, fixture *recoveryfixture.RecoveryFixture) {
	t.Helper()
	owner, err := fixture.Resource.TryAcquireUseOwner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	request := fixture.Resource.Request()
	reservation, err := fixture.Resource.Reserve(t.Context(), usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: request.TaskID, SHA256: request.RequestSHA256})
	if err = errors.Join(err, owner.Release()); err != nil {
		t.Fatal(err)
	}
	recoveryfixture.PersistSelectionOperation(t, fixture, pendingAdmissionHelperRequest(t, fixture, reservation))
}

func persistPendingAdmissionWithExpiredVerification(t *testing.T, fixture *recoveryfixture.RecoveryFixture) {
	t.Helper()
	persistPendingAdmissionUse(t, fixture)
	recoveryfixture.PersistSelectionOperation(t, fixture, expiredVerificationRequest(t, fixture))
}

// pendingAdmissionUseChild runs the calling test's fault half in a child
// process holding the workspace use owner, or returns nil in the parent.
func pendingAdmissionUseChild(t *testing.T, persist func(*testing.T, *recoveryfixture.RecoveryFixture)) *recoveryfixture.RecoveryFixture {
	t.Helper()
	fixture := ownerrelease.OwnerReleaseRecoveryFixture(t, persist, pendingAdmissionHelperID)
	if fixture != nil {
		recoveryfixture.RecoveryUseOwner(t, fixture)
	}
	return fixture
}

// expiredVerificationRequest is a different, expired verification helper
// whose closure would seal its unlaunched fence.
func expiredVerificationRequest(t *testing.T, fixture *recoveryfixture.RecoveryFixture) workspace.OperationRequest {
	t.Helper()
	request := recoveryfixture.RecoveryOperationRequest(t, fixture, expiredVerificationID, workspace.OperationVerify, usecontract.Subject{Kind: usecontract.SubjectOperation, ID: expiredVerificationID, SHA256: taskdigest.ComputeSHA256([]byte("verification"))})
	request.Deadline = time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano)
	request.Arguments = []string{"/usr/bin/true"}
	return request
}

// watchDuration is the public status action's watch and deadline.
const watchDuration = 500 * time.Millisecond

// watchOutcome keeps the status action's own error beside its public
// projection, which drops the error of a pending exit 3.
type watchOutcome struct {
	actionErr error
	result    commandcapture.Result
}

// watchStatus runs the public status action and its projection over the
// fixture's production store, as workspaceCommand does under its use owner.
func (watcher Watcher) watchStatus(t *testing.T, fixture *recoveryfixture.RecoveryFixture, operationID string) watchOutcome {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), watchDuration)
	defer cancel()
	return watcher.workspaceWatch(ctx, fixture, operationID)
}

func (watcher Watcher) workspaceWatch(ctx context.Context, fixture *recoveryfixture.RecoveryFixture, operationID string) watchOutcome {
	a := commandinput.Values{WorkspaceOptions: commandinput.WorkspaceOptions{WorkspaceAction: "status", WorkspaceOperationID: operationID}, Watch: watchDuration}
	ack, err := workspacecommand.Action(ctx, a, fixture.Store, fixture.Resource, watcher(workspacecase.Inputs{}), time.Minute)
	return watchOutcome{actionErr: err, result: commandcapture.Of(workspacecommand.ActionResponse(ctx, fixture.Store, fixture.Resource, a.WorkspaceAction, false, ack, controlresponse.New("workspace"), err))}
}

// assertPendingWorkspaceVisible requires the response to describe the
// still-reserved workspace and the selected operation. That description is
// the resource's own projection; it is independent of the observer's exit.
func assertPendingWorkspaceVisible(t *testing.T, selector string, result commandcapture.Result) {
	t.Helper()
	described := result.Response.Workspace
	if described == nil || described.State != "busy" || described.NextAction != "watch_workspace" || described.OperationID != selector {
		t.Fatalf("watch with selector %q described %+v; want the busy workspace to watch", selector, described)
	}
}

// watchSelectors are the nil and exact operation selectors of a watch.
var watchSelectors = map[string]string{"no selector": "", "exact selector": pendingAdmissionHelperID}

func (watcher Watcher) WatchReturnsUseFaultJoinedWithPending(t *testing.T) {
	for name, selector := range watchSelectors {
		t.Run(name, func(t *testing.T) {
			fixture := pendingAdmissionUseChild(t, persistPendingAdmissionUse)
			if fixture == nil {
				return
			}
			fault := operationrelease.Inject(t, fixture.Store, pendingAdmissionHelperID)
			observed := responseclock.Run(t, func() watchOutcome { return watcher.watchStatus(t, fixture, selector) })
			result := observed.result
			if workspacepending.PendingError(observed.actionErr) {
				t.Fatalf("watch with selector %q classified its use fault as pending: %v", selector, observed.actionErr)
			}
			if !fault.Fired || result.Code != 1 || !errors.Is(result.Err, operationrelease.ErrUnlock) || !errors.Is(result.Err, workspace.ErrPending) {
				t.Fatalf("watch with selector %q = %+v; want exit 1 with the whole use fault", selector, result)
			}
			if result.Response.Workspace == nil || result.Response.Workspace.OperationID != selector {
				t.Fatalf("watch with selector %q lost its operation ID: %+v", selector, result.Response.Workspace)
			}
		})
	}
}

// The bubble's clock advances only while every goroutine is durably blocked,
// so record I/O consumes neither the watch nor the response-read budget. The
// exact elapsed time proves the pending watch returns at its virtual deadline;
// it is not a native latency bound.
func (watcher Watcher) WatchPendingOnlyExpiresAsPending(t *testing.T) {
	for name, selector := range watchSelectors {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fixture := newPendingAdmissionUse(t)
				started := time.Now()
				observed := watcher.watchStatus(t, fixture, selector)
				if !errors.Is(observed.actionErr, context.DeadlineExceeded) || !workspacepending.PendingError(observed.actionErr) {
					t.Fatalf("expired watch with selector %q = %v; want its own deadline classified as pending", selector, observed.actionErr)
				}
				if observed.result.Code != 3 || observed.result.Err != nil {
					t.Fatalf("pending watch with selector %q = %+v; want exit 3", selector, observed.result)
				}
				assertPendingWorkspaceVisible(t, selector, observed.result)
				if elapsed := time.Since(started); elapsed != watchDuration {
					t.Fatalf("pending watch with selector %q returned after %v, want exactly its %v watch", selector, elapsed, watchDuration)
				}
			})
		})
	}
}

// canceledPollDelay cancels after the first poll interval has elapsed, so
// the watcher has completed a poll and is durably blocked in its next wait.
const canceledPollDelay = 150 * time.Millisecond

// Canceling only the observer is a fault of that observer: its pending
// marker stays joined with the cancellation, but the whole error is not
// pending. The workspace itself is still busy and is described as such.
func (watcher Watcher) WatchCancellationDuringPollIsNotPending(t *testing.T) {
	for name, selector := range watchSelectors {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fixture := newPendingAdmissionUse(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				started := time.Now()
				outcomes := make(chan watchOutcome, 1)
				go func() { outcomes <- watcher.workspaceWatch(ctx, fixture, selector) }()
				time.Sleep(canceledPollDelay)
				cancel()
				observed := <-outcomes
				if elapsed := time.Since(started); elapsed != canceledPollDelay {
					t.Fatalf("canceled watch with selector %q returned after %v, want exactly its %v cancellation", selector, elapsed, canceledPollDelay)
				}
				assertCanceledWatch(t, selector, observed)
			})
		})
	}
}

func assertCanceledWatch(t *testing.T, selector string, observed watchOutcome) {
	t.Helper()
	for _, err := range []error{observed.actionErr, observed.result.Err} {
		if !errors.Is(err, workspace.ErrPending) || !errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || workspacepending.PendingError(err) {
			t.Fatalf("canceled watch with selector %q = %v; want cancellation retained and not pending", selector, err)
		}
	}
	if observed.result.Code != 1 || observed.result.Response.Error == "" {
		t.Fatalf("canceled watch with selector %q = code %d, error %q; want exit 1 with the reported cause", selector, observed.result.Code, observed.result.Response.Error)
	}
	assertPendingWorkspaceVisible(t, selector, observed.result)
}

// observeExpiredVerification observes the workspace selecting the expired
// verification helper and reads that helper's unlaunched fence.
func (watcher Watcher) observeExpiredVerification(t *testing.T, fixture *recoveryfixture.RecoveryFixture) (observeErr, fenceErr error) {
	t.Helper()
	observeErr = workspacewatch.Observe(t.Context(), fixture.Store, fixture.Resource, watcher(workspacecase.Inputs{}), expiredVerificationID)
	selected, err := workspaceoperation.LoadOperation(t.Context(), fixture.Store, expiredVerificationID)
	if err != nil {
		t.Fatal(err)
	}
	_, fenceErr = selected.ReadLifetimeUnlaunchedContext(t.Context())
	if err = selected.Close(); err != nil {
		t.Fatal(err)
	}
	return observeErr, fenceErr
}

// TestWorkspaceObserveStopsBeforeSelectedOperationOnUseFault binds the
// no-effect claim to workspacewatch.Observe only: a final response may
// still describe the selected operation independently.
func (watcher Watcher) ObserveStopsBeforeSelectedOperationOnUseFault(t *testing.T) {
	fixture := pendingAdmissionUseChild(t, persistPendingAdmissionWithExpiredVerification)
	if fixture == nil {
		return
	}
	fault := operationrelease.Inject(t, fixture.Store, pendingAdmissionHelperID)
	err, fenceErr := watcher.observeExpiredVerification(t, fixture)
	if !fault.Fired || !errors.Is(err, operationrelease.ErrUnlock) || workspacepending.PendingError(err) || !task.RecordAbsent(fenceErr) {
		t.Fatalf("faulted observation = %v, selected fence %v; want the use fault before the selected operation", err, fenceErr)
	}
}

func (watcher Watcher) ObservePendingOnlyReachesSelectedOperation(t *testing.T) {
	fixture := newPendingAdmissionUse(t)
	recoveryfixture.OpenSelectionOperation(t, fixture, expiredVerificationRequest(t, fixture))
	err, fenceErr := watcher.observeExpiredVerification(t, fixture)
	causeassert.Require(t, "pending observation", err, workspace.ErrPending, lifetimerecord.ErrLifetimeUnlaunched)
	if fenceErr != nil {
		t.Fatalf("pending observation = %v, selected fence %v; want the selected outcome", err, fenceErr)
	}
}

type Watcher workspacecase.Bind
