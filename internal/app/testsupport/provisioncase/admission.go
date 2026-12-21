package provisioncase

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/operationqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/operationrelease"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspacecase"
	"github.com/hishamkaram/delegation-layer/internal/app/workspaceadmissionview"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	taskdispatchresult "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspacepending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"

	"github.com/hishamkaram/delegation-layer/internal/app/failureview"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	"golang.org/x/sys/unix"
)

var errFixtureSubmissionRefused = errors.New("fixture supervisor refused submission")

// armedOwnerUnlockFault fails the first lifetime-owner unlock of any
// workspace operation once armed.
type armedOwnerUnlockFault struct {
	faultfixture.BaseFaultInjector
	armed, fired bool
}

func (f *armedOwnerUnlockFault) OnLockFileBarrier(string) error      { return nil }
func (f *armedOwnerUnlockFault) OnLockParentDirBarrier(string) error { return nil }
func (f *armedOwnerUnlockFault) OnFlock(path string, operation int) error {
	separator := string(filepath.Separator)
	if f.armed && !f.fired && operation == unix.LOCK_UN && strings.Contains(path, separator+"workspace-operations"+separator) && strings.HasSuffix(path, separator+".lifetime-owner.lock") {
		f.fired = true
		return operationrelease.ErrUnlock
	}
	return nil
}

// refusingSubmissionRuntime refuses submission after the provision request is
// durable and arms the release fault for the admission's abort recovery.
type refusingSubmissionRuntime struct {
	operationqueue.Runtime
	fault *armedOwnerUnlockFault
}

func (r refusingSubmissionRuntime) OpenSaved(context.Context, *taskdir.Store, supervisorref.SupervisorRef, infrabinding.SavedBindingSource) (*pueue.Client, error) {
	r.fault.armed = true
	return nil, errFixtureSubmissionRefused
}

// provisionDispatch is one real dispatch of an isolated workspace over the
// fixture's production stores.
type Attempt struct {
	Runtime workspacesubmission.OperationRuntime
	// fault, when non-nil, is installed on every store the dispatch opens.
	Fault taskdir.FaultInjector
	// budget is the requested workspace budget, which sets the helper deadline.
	Budget string
	// taskID, when non-empty, is the caller's explicit task ID.
	TaskID string
}

// dispatchRefusedProvision dispatches an isolated workspace whose provision
// helper is persisted but never submitted, so Finish recovers the admission.
func (driver Driver) dispatchRefusedProvision(t *testing.T, fixture operationqueue.Fixture, fault *armedOwnerUnlockFault, hooked bool) taskdispatchresult.DispatchResult {
	t.Helper()
	var storeFault taskdir.FaultInjector
	if hooked {
		storeFault = fault
	}
	observed := driver.Dispatch(fixture, Attempt{Runtime: refusingSubmissionRuntime{Runtime: fixture.Runtime, fault: fault}, Fault: storeFault, Budget: "1m"})
	if observed.Workspace == nil || observed.Phase != taskdispatchresult.DispatchWorkspace || !errors.Is(observed.Failure, errFixtureSubmissionRefused) {
		t.Fatalf("refused provision dispatch = %+v", observed)
	}
	return observed
}

type pendingProvisionRuntime struct{ operationqueue.Runtime }

func (pendingProvisionRuntime) OpenSaved(context.Context, *taskdir.Store, supervisorref.SupervisorRef, infrabinding.SavedBindingSource) (*pueue.Client, error) {
	return nil, queueprotocol.ErrInFlight
}

func (driver Driver) dispatchPendingProvision(t *testing.T) taskdispatchresult.DispatchResult {
	t.Helper()
	fixture := operationqueue.New(t, driver.Bind)
	return driver.Dispatch(fixture, Attempt{Runtime: pendingProvisionRuntime{Runtime: fixture.Runtime}, Budget: "1m"})
}

func assertPendingProvisionState(t *testing.T, observed taskdispatchresult.DispatchResult) {
	t.Helper()
	if observed.Workspace == nil || observed.Phase != taskdispatchresult.DispatchWorkspace || observed.RecordPresence() != taskdispatchresult.RecordAbsent || !workspacepending.PendingError(observed.Failure) {
		t.Fatalf("pending provision dispatch = %+v", observed)
	}
	if observed.Workspace.OperationID == "" || observed.Workspace.Description.State != "busy" || observed.Workspace.Description.Path != "" {
		t.Fatalf("pending provision description = %+v", observed.Workspace)
	}
}

// dispatchWire projects a dispatch as the public dispatch command does and
// decodes the JSON response that command writes.
func (driver Driver) dispatchWire(t *testing.T, observed taskdispatchresult.DispatchResult) (commandcapture.Result, controlresponse.Envelope) {
	t.Helper()
	result := driver.Project(observed)
	var output bytes.Buffer
	if err := responsejson.WriteResponse(&output, "dispatch", &result.Response, result.Err); err != nil {
		t.Fatal(err)
	}
	var decoded controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	return result, decoded
}

// dispatchGuidance is the public verdict of a failed managed dispatch.
type dispatchGuidance struct {
	exit       int
	taskRecord string
	code       string
	nextAction string
	// watch requires the workspace status watch as the recovery command;
	// otherwise the response must carry no recovery command.
	watch bool
}

var (
	provisionPendingGuidance = dispatchGuidance{exit: 3, taskRecord: "not_created", code: "workspace_provision_pending", nextAction: "watch_workspace", watch: true}
	unknownRecordGuidance    = dispatchGuidance{exit: 2, taskRecord: "unknown", code: "workspace_busy", nextAction: "stop_and_report"}
	preparationFaultGuidance = dispatchGuidance{exit: 2, taskRecord: "not_created", code: "workspace_preparation_failed", nextAction: "stop_and_report"}
)

// requireDispatchGuidance serializes the dispatch and requires want in its
// exit and decoded JSON, which still names the observed helper. It returns
// the projection for fault-identity checks of the command error.
func (driver Driver) requireDispatchGuidance(t *testing.T, label string, observed taskdispatchresult.DispatchResult, want dispatchGuidance) commandcapture.Result {
	t.Helper()
	result, decoded := driver.dispatchWire(t, observed)
	recovery := ""
	if want.watch {
		recovery = workspaceadmissionview.StatusCommand(observed.Root, observed.Workspace.Description.ID)
	}
	failure := decoded.Failure
	if result.Code != want.exit || decoded.TaskRecord != want.taskRecord || failure == nil || failure.Code != want.code || failure.Stage != "prepare-workspace" || failure.NextAction != want.nextAction || failure.RecoveryCommand != recovery || decoded.Error != failureview.Message(want.code) {
		t.Fatalf("%s: exit %d, wire response %+v (failure %+v); want %+v", label, result.Code, decoded, failure, want)
	}
	if decoded.Workspace == nil || decoded.Workspace.OperationID != observed.Workspace.OperationID || decoded.Workspace.State != "busy" {
		t.Fatalf("%s: wire workspace %+v; want the busy workspace of helper %q", label, decoded.Workspace, observed.Workspace.OperationID)
	}
	return result
}

// The scheduling controls change one public fact of a real pending dispatch.
func (driver Driver) assertPendingProvisionProjectionControls(t *testing.T, observed taskdispatchresult.DispatchResult) {
	t.Helper()
	t.Run("unknown record", func(t *testing.T) {
		candidate := observed
		candidate.Record = taskdispatchresult.RecordUnknown
		result := driver.requireDispatchGuidance(t, "unknown record", candidate, unknownRecordGuidance)
		if !errors.Is(result.Err, queueprotocol.ErrInFlight) || !workspacepending.PendingError(result.Err) {
			t.Fatalf("unknown record command error = %v; want the pending scheduling cause", result.Err)
		}
	})
	t.Run("concrete fault", func(t *testing.T) {
		candidate := observed
		candidate.Failure = prooferr.JoinOutcome(candidate.Failure, task.ErrEvidenceFault)
		result := driver.requireDispatchGuidance(t, "concrete fault", candidate, preparationFaultGuidance)
		causeassert.Require(t, "concrete fault command", result.Err, task.ErrEvidenceFault)
		if !errors.Is(result.Err, queueprotocol.ErrInFlight) || workspacepending.PendingError(result.Err) {
			t.Fatalf("concrete fault command error = %v; want the whole joined fault", result.Err)
		}
	})
}

// This admission stops while scheduling, before any helper observation.
func (driver Driver) ProvisionPendingSurvivesPublicProjection(t *testing.T) {
	observed := driver.dispatchPendingProvision(t)
	assertPendingProvisionState(t, observed)
	driver.requireDispatchGuidance(t, "pending scheduling", observed, provisionPendingGuidance)
	driver.assertPendingProvisionProjectionControls(t, observed)
}

// observedHelperBudget is the scheduled helper's budget. It outlasts the
// admission observer's private workspace.DefaultBudget and the barrier hold,
// so only the observer's own deadline expires.
const observedHelperBudget = "1h"

// observerExpiryMargin keeps a barrier holding past the admission observer's
// budget, so that observer's deadline ends its wait before the hold does.
const observerExpiryMargin = time.Second

// explicitDispatchTaskID is a caller-chosen task ID; a failed admission does
// not prove its record absent.
var explicitDispatchTaskID = strings.Repeat("8", 32)

// scheduledHelperJournal names the provision helper of a workspace-operations
// journal lock path, or returns "" for any other lock.
func scheduledHelperJournal(path, lock string) string {
	directory := filepath.Dir(path)
	if filepath.Base(path) != lock || filepath.Base(filepath.Dir(directory)) != "workspace-operations" {
		return ""
	}
	return filepath.Base(directory)
}

// observationLoad counts opens of the one helper's journal lock. Its first
// open creates the helper inside Schedule, after which the supervisor add has
// submitted it; its second is the admission observer's load after Schedule,
// Close and the post-Schedule context check. Finish opens it again later.
type observationLoad struct {
	t        *testing.T
	adds     *atomic.Int32
	helperID string
	opens    int
}

// opened records one lock open and reports whether it is the observer's load.
func (l *observationLoad) opened(path string) bool {
	id := scheduledHelperJournal(path, ".operation.lock")
	if id == "" {
		return false
	}
	if l.helperID == "" {
		l.helperID = id
	}
	if id != l.helperID {
		l.t.Errorf("dispatch opened a second helper %q beside %q", id, l.helperID)
		return false
	}
	l.opens++
	if l.opens != 2 {
		return false
	}
	if adds := l.adds.Load(); adds != 1 {
		l.t.Errorf("observer load of helper %q followed %d supervisor adds, want the one scheduling add", id, adds)
	}
	return true
}

func (l *observationLoad) requireObserved(t *testing.T, observed taskdispatchresult.DispatchResult) {
	t.Helper()
	if l.opens < 2 || l.helperID == "" || observed.Workspace == nil || observed.Workspace.OperationID != l.helperID {
		t.Fatalf("helper %q opened %d times, dispatch workspace %+v; want the scheduled helper observed", l.helperID, l.opens, observed.Workspace)
	}
	if adds := l.adds.Load(); adds != 1 {
		t.Fatalf("supervisor adds = %d, want the one scheduling add", adds)
	}
}

// observationDeadlineBarrier holds the helper journal lock from a second
// descriptor once the admission observer loads it. The holder sleeps on a
// bubble timer past the observer's budget, so the observer's lock wait ends at
// its own deadline; Finish then waits for the release on virtual time.
type observationDeadlineBarrier struct {
	faultfixture.BaseFaultInjector
	load     observationLoad
	holding  bool
	released chan struct{}
}

func newObservationDeadlineBarrier(t *testing.T, fixture operationqueue.Fixture) *observationDeadlineBarrier {
	return &observationDeadlineBarrier{load: observationLoad{t: t, adds: fixture.Adds}, released: make(chan struct{})}
}

func (b *observationDeadlineBarrier) OnLockFileBarrier(string) error      { return nil }
func (b *observationDeadlineBarrier) OnLockParentDirBarrier(string) error { return nil }
func (b *observationDeadlineBarrier) OnFlock(string, int) error           { return nil }

// OnLockOpen is the sync point: reopening an existing lock issues no barrier.
func (b *observationDeadlineBarrier) OnLockOpen(path string) error {
	if !b.load.opened(path) {
		return nil
	}
	held, err := unix.Open(path, unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	if err = unix.Flock(held, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return errors.Join(err, unix.Close(held))
	}
	b.holding = true
	go func() {
		defer close(b.released)
		time.Sleep(workspace.DefaultBudget + observerExpiryMargin)
		if closeErr := unix.Close(held); closeErr != nil {
			b.load.t.Error(closeErr)
		}
	}()
	return nil
}

// requireHeldDeadline requires that the observer's load was held and that its
// own deadline, not a registration read, ended the scheduled admission.
func (b *observationDeadlineBarrier) requireHeldDeadline(t *testing.T, observed taskdispatchresult.DispatchResult) {
	t.Helper()
	b.load.requireObserved(t, observed)
	if !b.holding {
		t.Fatal("barrier never held the observer's helper load")
	}
	<-b.released
	failure := observed.Failure
	if observed.Phase != taskdispatchresult.DispatchWorkspace || !errors.Is(failure, task.ErrLockBusy) || !errors.Is(failure, context.DeadlineExceeded) || !errors.Is(failure, workspace.ErrPending) || !workspacepending.PendingError(failure) {
		t.Fatalf("held observation dispatch = %v in phase %v; want the observer's lock wait expired as pending", failure, observed.Phase)
	}
	finished := observed.Workspace
	if finished.AbortError != nil || finished.DescriptionError != nil || finished.CloseError != nil || finished.Description.State != "busy" || finished.Description.Path != "" {
		t.Fatalf("held observation finish = %+v; want the provisioning workspace described without faults", finished)
	}
	requireHelperDeadlineAhead(t, observed)
}

// requireHelperDeadlineAhead reopens the helper journal after the dispatch
// closed its stores: virtual time spent only the observer's budget.
func requireHelperDeadlineAhead(t *testing.T, observed taskdispatchresult.DispatchResult) {
	t.Helper()
	store, err := taskdir.OpenStore(observed.Root)
	if err != nil {
		t.Fatal(err)
	}
	operation, err := workspaceoperation.LoadOperation(t.Context(), store, observed.Workspace.OperationID)
	if err != nil {
		t.Fatal(errors.Join(err, store.Close()))
	}
	deadline := operation.Deadline()
	if err = errors.Join(operation.Close(), store.Close()); err != nil {
		t.Fatal(err)
	}
	if !time.Now().Before(deadline) {
		t.Fatalf("helper deadline %v passed by %v; want only the observer budget spent", deadline, time.Now())
	}
}

// Inside the bubble, PrepareDispatch's private workspace.DefaultBudget runs
// on virtual time, which advances only while every goroutine is durably
// blocked: real Schedule, Close, record and Git I/O spend none of it.
func (driver Driver) dispatchHeldObservation(t *testing.T, fixture operationqueue.Fixture, taskID string) taskdispatchresult.DispatchResult {
	t.Helper()
	barrier := newObservationDeadlineBarrier(t, fixture)
	observed := driver.Dispatch(fixture, Attempt{Runtime: fixture.Runtime, Fault: barrier, Budget: observedHelperBudget, TaskID: taskID})
	barrier.requireHeldDeadline(t, observed)
	return observed
}

func (driver Driver) ObservationDeadlineReachesPublicJSON(t *testing.T) {
	fixture := operationqueue.New(t, driver.Bind)
	synctest.Test(t, func(t *testing.T) {
		observed := driver.dispatchHeldObservation(t, fixture, "")
		if observed.RecordPresence() != taskdispatchresult.RecordAbsent {
			t.Fatalf("held observation record = %v, want absent", observed.Record)
		}
		result := driver.requireDispatchGuidance(t, "observer deadline", observed, provisionPendingGuidance)
		if !errors.Is(result.Err, task.ErrLockBusy) || !errors.Is(result.Err, context.DeadlineExceeded) || !workspacepending.PendingError(result.Err) {
			t.Fatalf("pending observation command error = %v; want the whole pending deadline", result.Err)
		}
	})
}

// An explicit task ID leaves the record unknown, so the same pending
// observation must not claim not-created recovery.
func (driver Driver) ObservationDeadlineWithExplicitIDStaysUnknown(t *testing.T) {
	fixture := operationqueue.New(t, driver.Bind)
	synctest.Test(t, func(t *testing.T) {
		observed := driver.dispatchHeldObservation(t, fixture, explicitDispatchTaskID)
		if observed.TaskID != explicitDispatchTaskID || observed.RecordPresence() != taskdispatchresult.RecordUnknown {
			t.Fatalf("explicit held observation = task %q, record %v; want the unknown explicit record", observed.TaskID, observed.Record)
		}
		result := driver.requireDispatchGuidance(t, "explicit observer deadline", observed, unknownRecordGuidance)
		if !errors.Is(result.Err, task.ErrLockBusy) || !errors.Is(result.Err, context.DeadlineExceeded) || !workspacepending.PendingError(result.Err) {
			t.Fatalf("explicit observation command error = %v; want the whole pending deadline", result.Err)
		}
	})
}

// observationOwnerDeadlineFault parks the admission observer's first
// lifetime-owner acquisition of the helper on a bubble timer past the
// observer's budget, then fails that owner's unlock once. Acquisition then
// detects the observer's deadline and rolls back by closing the owner, whose
// unlock fails: no lease is returned and no intent is read, so the deadline
// is joined with that concrete owner-unlock fault.
type observationOwnerDeadlineFault struct {
	faultfixture.BaseFaultInjector
	load          observationLoad
	parked, fired bool
}

func (f *observationOwnerDeadlineFault) OnLockFileBarrier(string) error      { return nil }
func (f *observationOwnerDeadlineFault) OnLockParentDirBarrier(string) error { return nil }

// OnLockOpen counts the helper's opens: reopening a lock issues no barrier.
func (f *observationOwnerDeadlineFault) OnLockOpen(path string) error {
	f.load.opened(path)
	return nil
}

func (f *observationOwnerDeadlineFault) OnFlock(path string, operation int) error {
	if f.load.opens != 2 || scheduledHelperJournal(path, ".lifetime-owner.lock") != f.load.helperID {
		return nil
	}
	if operation&unix.LOCK_EX != 0 && !f.parked {
		f.parked = true
		time.Sleep(workspace.DefaultBudget + observerExpiryMargin)
		return nil
	}
	if operation == unix.LOCK_UN && f.parked && !f.fired {
		f.fired = true
		return operationrelease.ErrUnlock
	}
	return nil
}

// The failed owner release keeps its lock until the child process exits; the
// parent then proves every recorded operation owner free.
func (driver Driver) ObservationDeadlineKeepsJoinedFault(t *testing.T) {
	fixture, child := operationqueue.OwnerRelease(t, driver.Bind)
	if !child {
		return
	}
	synctest.Test(t, func(t *testing.T) {
		fault := &observationOwnerDeadlineFault{load: observationLoad{t: t, adds: fixture.Adds}}
		observed := driver.Dispatch(fixture, Attempt{Runtime: fixture.Runtime, Fault: fault, Budget: observedHelperBudget})
		fault.load.requireObserved(t, observed)
		if !fault.parked || !fault.fired || observed.RecordPresence() != taskdispatchresult.RecordAbsent {
			t.Fatalf("owner fault parked %t, fired %t, record %v; want the observer's release fault before any record", fault.parked, fault.fired, observed.Record)
		}
		guidance := preparationFaultGuidance
		// Unresolved owner cleanup is an operational command-close failure.
		guidance.exit = 1
		result := driver.requireDispatchGuidance(t, "joined observer fault", observed, guidance)
		for _, err := range []error{observed.Failure, result.Err} {
			if !errors.Is(err, operationrelease.ErrUnlock) || !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, workspace.ErrPending) || workspacepending.PendingError(err) {
				t.Fatalf("joined observer fault = %v; want the deadline joined with the release fault, not pending", err)
			}
		}
	})
}

func (driver Driver) AbortKeepsOwnerFaultJoinedWithPending(t *testing.T) {
	fixture, child := operationqueue.OwnerRelease(t, driver.Bind)
	if !child {
		return
	}
	fault := &armedOwnerUnlockFault{}
	observed := driver.dispatchRefusedProvision(t, fixture, fault, true)
	abortErr := observed.Workspace.AbortError
	if !fault.fired || !errors.Is(abortErr, workspace.ErrPending) || !errors.Is(abortErr, operationrelease.ErrUnlock) || workspacepending.PendingError(abortErr) {
		t.Fatalf("abort recovery = %v (fired %t); want pending joined with the release fault", abortErr, fault.fired)
	}
	result := driver.Project(observed)
	if !errors.Is(observed.Err(), operationrelease.ErrUnlock) || !errors.Is(result.Err, operationrelease.ErrUnlock) || !errors.Is(result.Err, errFixtureSubmissionRefused) {
		t.Fatalf("dispatch %v, command %+v; want the release fault beside the original failure", observed.Err(), result)
	}
}

func (driver Driver) AbortPendingOnlyStaysSuppressed(t *testing.T) {
	observed := driver.dispatchRefusedProvision(t, operationqueue.New(t, driver.Bind), &armedOwnerUnlockFault{}, false)
	if abortErr := observed.Workspace.AbortError; abortErr != nil {
		t.Fatalf("pending abort recovery = %v; want it suppressed", abortErr)
	}
	if result := driver.Project(observed); !errors.Is(result.Err, errFixtureSubmissionRefused) {
		t.Fatalf("command %+v; want the original failure", result)
	}
}

type Driver struct {
	Bind     workspacecase.Bind
	Dispatch func(operationqueue.Fixture, Attempt) taskdispatchresult.DispatchResult
	Project  func(taskdispatchresult.DispatchResult) commandcapture.Result
}
