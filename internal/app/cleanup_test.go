package app

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/app/dispatchcustody"
	"github.com/hishamkaram/delegation-layer/internal/app/schedulercleanup"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/dispatchproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/lifetimelease"
	"github.com/hishamkaram/delegation-layer/internal/app/workspaceuse"
	cleanupfixture "github.com/hishamkaram/delegation-layer/internal/app/workspaceuse/testsupport"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	taskcontinuecmd "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/continuecmd"
	taskdispatchresult "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	tasksessionref "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
	tasksubmissionresult "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submissionresult"
	tasktaskcreation "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspaceadmission "github.com/hishamkaram/delegation-layer/internal/workspaces/admission"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	workspacepending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
)

func TestTaskCommandProjectionRetainsAdmissionCleanup(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	releaseErr := errors.New("native admission release failed")
	for _, test := range []struct {
		name  string
		build func() commandResult
		store *taskdir.Store
	}{
		{name: "dispatch", store: store, build: func() commandResult {
			return dispatchCommandResult(taskdispatchresult.DispatchResult{
				Creation:     &tasktaskcreation.CreationResult{Submission: &tasksubmissionresult.SubmissionResult{}},
				StoreCleanup: store, StoreCloseError: releaseErr,
			})
		}},
		{name: "dispatched continuation", store: store, build: func() commandResult {
			return continuationCommandResult(taskcontinuecmd.ContinuationResult{
				Mode: providercontract.ContinuationNative,
				Dispatch: &taskdispatchresult.DispatchResult{
					Creation:     &tasktaskcreation.CreationResult{Submission: &tasksubmissionresult.SubmissionResult{}},
					StoreCleanup: store, StoreCloseError: releaseErr,
				},
			})
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := test.build()
			var cleanup *dispatchcustody.Error
			if result.code != 1 || !errors.Is(result.err, releaseErr) || !errors.As(result.err, &cleanup) {
				t.Fatalf("cleanup lost in command projection: code=%d err=%v", result.code, result.err)
			}
			if !cleanup.Holds(test.store) {
				t.Fatal("command error lost the exact unresolved resource owner")
			}
			if next := result.response.Continuation; next != nil && (next.Resumable || next.ContinueCommand != "") {
				t.Fatalf("unresolved admission cleanup advertised continuation: %+v", next)
			}
		})
	}
}

func TestTaskObservationCleanupKeepsOnlyUnresolvedBorrowedStore(t *testing.T) {
	for _, kind := range []string{"repair", "workspace"} {
		t.Run(kind, func(t *testing.T) { assertObservationCleanupStore(t, kind) })
	}
}

func assertObservationCleanupStore(t *testing.T, kind string) {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	other, err := taskdir.OpenStore(store.Root)
	if err != nil {
		t.Fatal(err)
	}
	lease := lifetimelease.Acquire(t, store)
	cleanup := lease.Release
	t.Cleanup(func() {
		store.SetFaultInjector(nil)
		if closeErr := errors.Join(cleanup(), other.Close()); closeErr != nil {
			t.Error(closeErr)
		}
	})
	fault := errors.New("observation cleanup unlock failure")
	store.SetFaultInjector(&lifetimelease.UnlockFault{Cause: fault})
	var cleanupErr error
	if kind == "repair" {
		cleanupErr = lease.ReleaseWithError(nil)
	} else {
		owner := workspaceuse.Borrow(store)
		cleanup = func() error { return owner.CloseAfter(nil) }
		cleanupErr = owner.CloseAfter(lease.ReleaseWithError(nil))
	}
	if !errors.Is(cleanupErr, fault) {
		t.Fatalf("native failure did not preserve cleanup ownership: %v", cleanupErr)
	}
	result := commandResult{err: cleanupErr}
	closeObservationStore(&result, store)
	if _, pinErr := store.PinRootContext(t.Context()); pinErr != nil {
		t.Fatalf("observation closed the borrowed Store behind unresolved cleanup: %v", pinErr)
	}
	closeObservationStore(&result, other)
	if _, pinErr := other.PinRootContext(t.Context()); !errors.Is(pinErr, os.ErrClosed) {
		t.Fatalf("cleanup retained a different Store for the same root: %v", pinErr)
	}
	store.SetFaultInjector(nil)
	if err = cleanup(); err != nil {
		t.Fatal(err)
	}
	closeObservationStore(&result, store)
	if _, pinErr := store.PinRootContext(t.Context()); !errors.Is(pinErr, os.ErrClosed) {
		t.Fatalf("resolved cleanup still retained the borrowed Store: %v", pinErr)
	}
}

func TestContinuedDispatchRetainsItsActualCleanupOwner(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	other, err := taskdir.OpenStore(store.Root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := other.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	settle, leaseFault := lifetimelease.RetainProjection(t, store, strings.Repeat("a", 32))
	cause := errors.New("supervisor refuses continuation")
	abort := errors.New("workspace abort failed")
	description := errors.New("workspace description failed")
	closeErr := errors.New("workspace close failed")
	assessment := resourceadmission.NewAssessment(time.Now(), resourceadmission.Scope{}, resourceadmission.Findings{})
	finished := workspaceadmission.AdmissionFinish{
		Description: workspacedescription.Description{ID: "retained-workspace", State: "ready"},
		AbortError:  abort, DescriptionError: description, CloseError: closeErr,
	}
	dispatched := taskdispatchresult.DispatchResult{
		Root: store.Root, RootID: store.RootID, TaskID: strings.Repeat("c", 32), Record: taskdispatchresult.RecordAbsent,
		Phase: taskdispatchresult.DispatchPredecessor, Failure: admissionfailure.WithStage("resolve-predecessor", cause),
		Workspace: &finished, Resources: &assessment, StoreCleanup: store, StoreCloseError: leaseFault,
	}
	result := continuationCommandResult(taskcontinuecmd.ContinuationResult{
		Root: store.Root, RootID: store.RootID, Dispatch: &dispatched,
	})
	assertContinueProjectionCleanup(t, result, []*taskdir.Store{store}, []error{cause, abort, description, closeErr, leaseFault})
	if result.response.Workspace == nil || result.response.Workspace.ID != finished.Description.ID || result.response.ResourceAdmission == nil {
		t.Fatal("Continue lost nested admission description or resource assessment")
	}
	closeObservationStore(&result, other)
	if _, pinErr := other.PinRootContext(t.Context()); !errors.Is(pinErr, os.ErrClosed) {
		t.Fatalf("cleanup retained a nonowner Store for the same root: %v", pinErr)
	}
	if _, pinErr := store.PinRootContext(t.Context()); pinErr != nil {
		t.Fatalf("closing nonowner Store closed the retained cleanup owner: %v", pinErr)
	}
	if err = settle(); err != nil {
		t.Fatal(err)
	}
	closeObservationStore(&result, store)
	if _, pinErr := store.PinRootContext(t.Context()); !errors.Is(pinErr, os.ErrClosed) {
		t.Fatalf("settled dispatch cleanup did not close its exact Store: %v", pinErr)
	}
}

func assertContinueProjectionCleanup(t *testing.T, result commandResult, stores []*taskdir.Store, causes []error) {
	t.Helper()
	if result.code != 1 || result.response.TaskID != strings.Repeat("c", 32) || result.response.TaskRecord != "not_created" {
		t.Fatalf("cleanup changed the absent successor envelope: %+v", result)
	}
	counts := dispatchproof.Count(result.err, stores)
	for _, store := range stores {
		counts.RequireStore(t, store)
		closeObservationStore(&result, store)
		if errors.Is(result.err, task.ErrLockBusy) {
			t.Fatal("projection attempted to close a Store behind unresolved cleanup")
		}
		if _, err := store.PinRootContext(t.Context()); err != nil {
			t.Fatalf("projection closed Store behind its unresolved lease: %v", err)
		}
	}
	counts.RequireCauses(t, causes)
}

func TestContinueDispatchFailureKeepsIdentityAndContinuationMetadata(t *testing.T) {
	for _, test := range []struct {
		record   taskdispatchresult.TaskRecordPresence
		presence string
	}{
		{taskdispatchresult.RecordAbsent, "not_created"},
		{taskdispatchresult.RecordUnknown, "unknown"},
		{taskdispatchresult.RecordCreated, "created"},
	} {
		t.Run(test.presence, func(t *testing.T) {
			cause := errors.New("predecessor failure")
			dispatched := taskdispatchresult.DispatchResult{
				RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("a", 32), Record: test.record,
				Phase: taskdispatchresult.DispatchPredecessor, Failure: admissionfailure.WithStage("resolve-predecessor", cause),
			}
			observed := taskcontinuecmd.ContinuationResult{
				RootID: strings.Repeat("a", 32), PredecessorID: strings.Repeat("b", 32),
				Mode: providercontract.ContinuationNative, SessionSource: tasksessionref.ContinuationSessionObserved,
				Dispatch: &dispatched,
			}
			result := continuationCommandResult(observed)
			if result.response.TaskID != dispatched.TaskID || result.response.TaskRecord != test.presence || !errors.Is(result.err, cause) {
				t.Fatalf("dispatched continuation lost successor presence: %+v", result)
			}
			next := result.response.Continuation
			if next == nil || next.PredecessorID != strings.Repeat("b", 32) || next.Mode != string(providercontract.ContinuationNative) || next.SessionSource != string(tasksessionref.ContinuationSessionObserved) {
				t.Fatalf("ordinary dispatched continuation lost metadata: %+v", next)
			}
		})
	}
}

func joinedObservationFailure(t *testing.T, kind string) (*taskdir.Store, func() error, error) {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	lease := lifetimelease.Acquire(t, store)
	cleanup := lease.Release
	t.Cleanup(func() {
		store.SetFaultInjector(nil)
		if err := cleanup(); err != nil {
			t.Error(err)
		}
	})
	store.SetFaultInjector(&cleanupfixture.JoinedCleanupFault{Name: ".lifetime-owner.lock", Cause: errors.New("joined cleanup fault")})
	if kind == "workspace" {
		owner := workspaceuse.Borrow(store)
		cleanup = func() error { return owner.CloseAfter(nil) }
		return store, cleanup, owner.CloseAfter(lease.ReleaseWithError(nil))
	}
	return store, cleanup, lease.ReleaseWithError(errors.New("work failed"))
}

func TestJoinedObservationCleanupRetainsExactLaterStore(t *testing.T) {
	for _, kind := range []string{"lifetime", "workspace"} {
		for _, order := range []string{"settled-first", "pending-first"} {
			t.Run(kind+"/"+order, func(t *testing.T) { assertJoinedObservationStore(t, kind, order) })
		}
	}
}

func assertJoinedObservationStore(t *testing.T, kind, order string) {
	t.Helper()
	historicalStore, settleFirst, historical := joinedObservationFailure(t, kind)
	historicalStore.SetFaultInjector(nil)
	if err := settleFirst(); err != nil {
		t.Fatal(err)
	}
	store, settle, pending := joinedObservationFailure(t, kind)
	other, err := taskdir.OpenStore(store.Root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := other.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	joined := errors.Join(historical, fmt.Errorf("nested: %w", pending))
	if order == "pending-first" {
		joined = errors.Join(pending, fmt.Errorf("nested: %w", historical))
	}
	result := commandResult{err: joined}
	closeObservationStore(&result, store)
	if !errors.Is(result.err, joined) || errors.Is(result.err, task.ErrLockBusy) {
		t.Fatal("attempted Store.Close behind a later pending owner")
	}
	if _, err = store.PinRootContext(t.Context()); err != nil {
		t.Fatalf("historical first cleanup hid exact later Store owner: %v", err)
	}
	closeObservationStore(&result, other)
	if _, err = other.PinRootContext(t.Context()); !errors.Is(err, os.ErrClosed) {
		t.Fatal("retained another Store on same root")
	}
	store.SetFaultInjector(nil)
	if err = settle(); err != nil {
		t.Fatal(err)
	}
	closeObservationStore(&result, store)
	if _, err = store.PinRootContext(t.Context()); !errors.Is(err, os.ErrClosed) {
		t.Fatal("settled history retained Store")
	}
	if workspacepending.PendingError(errors.Join(workspace.ErrPending, result.err)) || !errors.Is(result.err, pending) {
		t.Fatal("historical fault became pending telemetry or was lost")
	}
}

func TestSchedulerCleanupProjectionRetainsStoreCloseOwner(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	projected := dispatchCommandResult(taskdispatchresult.DispatchResult{StoreCleanup: store, StoreCloseError: os.ErrPermission})
	marked := schedulercleanup.Classify(projected.err)
	var cleanup *dispatchcustody.Error
	if !errors.As(marked, &cleanup) || cleanup == nil || !cleanup.Holds(store) || !errors.Is(marked, runfailure.ErrTaskCleanupUnresolved) {
		t.Fatalf("scheduler lost failed Store-close owner: %v", marked)
	}
	if _, err := store.PinRootContext(t.Context()); err != nil {
		t.Fatal(err)
	}
}
