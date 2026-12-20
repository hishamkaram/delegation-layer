package operationdeadline

import (
	"context"
	"errors"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	admissionlifetimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	launchfixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspacecase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspaceretry"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	guardianfixture "github.com/hishamkaram/delegation-layer/internal/guardian/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspacebinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	workspaceclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	workspaceforget "github.com/hishamkaram/delegation-layer/internal/workspaces/forget"
	workspacepending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	operationfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operation"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

func SchedulingSurvivesObserverCancellationAfterAdd(t *testing.T, bind workspacecase.Bind) {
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
	observer, cancel := context.WithCancel(t.Context())
	defer cancel()
	var adds, enqueues atomic.Int32
	var receiptFault atomic.Bool
	options := pueue.Options{Environment: os.Environ(), Observer: workspaceAddCancellationObserver(t, operation, cancel, &adds, &enqueues, &receiptFault)}
	deps := workspacecase.Inputs{InitialSupervisorExecutable: supervisor.Binding().ClientExecutable, SupervisorOptions: options}
	err = workspacesubmission.ScheduleExistingOperation(observer, fixture.Store, operation, bind(deps))
	if err != nil || !errors.Is(observer.Err(), context.Canceled) || receiptFault.Load() {
		t.Fatalf("scheduling lost receipt-before-enqueue at observer cancellation: %v, observer=%v, receiptFault=%t", err, observer.Err(), receiptFault.Load())
	}
	if adds.Load() != 1 || enqueues.Load() != 1 || operation.Request().Deadline != request.Deadline {
		t.Fatalf("scheduling repeated or renewed the helper: add=%d enqueue=%d deadline=%s", adds.Load(), enqueues.Load(), operation.Request().Deadline)
	}
}

func workspaceAddCancellationObserver(t *testing.T, operation *workspaceoperation.Operation, cancel context.CancelFunc, adds, enqueues *atomic.Int32, receiptFault *atomic.Bool) func(queueprotocol.CommandEvent) {
	t.Helper()
	return func(event queueprotocol.CommandEvent) {
		if slices.Contains(event.Argv, "--help") {
			return
		}
		if event.Stage == "completed" && slices.Contains(event.Argv, "add") {
			adds.Add(1)
			cancel()
		}
		if event.Stage == "entry" && slices.Contains(event.Argv, "enqueue") {
			enqueues.Add(1)
			receipt, readErr := operation.Receipt(t.Context())
			if readErr != nil || receipt.NumericTaskID != 9 {
				receiptFault.Store(true)
			}
		}
	}
}

func SchedulingExpiredReplayOnlyClosesOriginalHelper(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	store, operation := operationfixture.NewOperationDeadline(t, time.Now().Add(-time.Second))
	before, err := controlrecord.MarshalCanonical(operation.Request())
	if err != nil {
		t.Fatal(err)
	}
	var commands atomic.Int32
	deps := workspacecase.Inputs{SupervisorOptions: pueue.Options{Observer: func(queueprotocol.CommandEvent) { commands.Add(1) }}}
	observer, cancel := context.WithCancel(t.Context())
	cancel()
	if err = workspacesubmission.ScheduleExistingOperation(observer, store, operation, bind(deps)); err != nil {
		t.Fatal(err)
	}
	fence, err := operation.ReadLifetimeUnlaunchedContext(t.Context())
	if err != nil || fence == nil || commands.Load() != 0 {
		t.Fatalf("expired helper performed control work rather than recording its no-launch proof: fence=%+v commands=%d err=%v", fence, commands.Load(), err)
	}
	_, err = operation.SubmissionPermit(t.Context())
	causeassert.Require(t, "expired replay reopened submission", err, lifetimerecord.ErrLifetimeUnlaunched)
	after, err := controlrecord.MarshalCanonical(operation.Request())
	if err != nil || string(before) != string(after) {
		t.Fatalf("expired replay changed the original request: %v", err)
	}
}

func RunningHelperObservationDoesNotContactSupervisor(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	store, operation := operationfixture.NewOperation(t)
	_, err := operation.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "pg:" + guardianfixture.TaskID, BootID: admissionlifetimefixture.InspectionRecoveryBootID(t), Deadline: operation.Deadline(),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ownerlease.Acquire(t.Context(), t, operation.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	var commands atomic.Int32
	deps := workspacecase.Inputs{SupervisorOptions: pueue.Options{Observer: func(queueprotocol.CommandEvent) { commands.Add(1) }}}
	if err = workspacesubmission.SubmitOperation(t.Context(), store, operation, bind(deps)); err != nil {
		t.Fatal(err)
	}
	if err = workspacesubmission.ScheduleExistingOperation(t.Context(), store, operation, bind(deps)); err != nil {
		t.Fatal(err)
	}
	if commands.Load() != 0 {
		t.Fatalf("running helper observation contacted supervisor %d times", commands.Load())
	}
	if _, err = operation.ReadLifetimeWorkerWaitContext(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("observation fabricated a live helper's completion: %v", err)
	}
}

func VerificationBeforeAuthorizationIsNotIndexed(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	fixture := recoveryfixture.NewRecoveryFixture(t)
	supervisor, _ := terminalfixture.NewSupervisor(t, fixture.Store)
	subject := usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: guardianfixture.TaskID, SHA256: taskdigest.ComputeSHA256([]byte("verification authorization"))}
	deps := workspacecase.Inputs{RunnerExecutable: launchfixture.Executable(t), InitialSupervisorExecutable: supervisor.Binding().ClientExecutable}
	operation, err := workspacesubmission.ScheduleOperation(t.Context(), fixture.Store, fixture.Resource, bind(deps), workspacesubmission.OperationSpec{Purpose: "verify-" + guardianfixture.TaskID + ".json", Kind: workspace.OperationVerify, Subject: subject, Budget: time.Minute, Arguments: []string{"/fixture/verify"}}, func(context.Context, *workspaceoperation.Operation) error { return context.DeadlineExceeded })
	defer func() {
		if closeErr := workspacesubmission.CloseOperation(operation); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if operation == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("fixture did not reach the pre-authorization boundary: operation=%v err=%v", operation, err)
	}
	ids, err := fixture.Resource.OperationIDs(t.Context())
	if err != nil || len(ids) != 0 {
		t.Fatalf("unauthorized verification became an unfinished resource use: %v, %v", ids, err)
	}
	if _, err = workspaceforget.ForgetInventory(t.Context(), fixture.Store, fixture.Resource, time.Minute); err != nil {
		t.Fatalf("unauthorized verification blocked forgetting: %v", err)
	}
}

func ExpiredFirstForgetCreatesOnlyMetadataAndFence(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	fixture := recoveryfixture.NewRecoveryFixture(t)
	supervisor, _ := terminalfixture.NewSupervisor(t, fixture.Store)
	intent := forgetcontract.ForgetIntent{
		SchemaVersion: task.SchemaVersion, WorkspaceID: fixture.Resource.Request().WorkspaceID,
		OperationID: guardianfixture.TaskID, BudgetNanos: int64(time.Minute), Deadline: time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano),
	}
	if err := fixture.Resource.RecordForgetIntent(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
	var commands atomic.Int32
	deps := workspacecase.Inputs{
		RunnerExecutable: launchfixture.Executable(t), InitialSupervisorExecutable: supervisor.Binding().ClientExecutable,
		SupervisorOptions: pueue.Options{Observer: func(queueprotocol.CommandEvent) { commands.Add(1) }},
	}
	id, handled, err := workspaceforget.ReconcileForgetOperation(t.Context(), fixture.Store, fixture.Resource, bind(deps), false, 0)
	if !handled || id == "" || !workspacepending.PendingError(err) || commands.Load() != 0 {
		t.Fatalf("expired metadata recovery contacted the supervisor: id=%s commands=%d err=%v", id, commands.Load(), err)
	}
	operation, err := workspaceoperation.LoadOperation(t.Context(), fixture.Store, id)
	if err != nil {
		t.Fatal(err)
	}
	fence, fenceErr := operation.ReadLifetimeUnlaunchedContext(t.Context())
	err = errors.Join(fenceErr, operation.Close())
	if err != nil || fence.Deadline != intent.Deadline {
		t.Fatalf("metadata-only recovery did not fence the original deadline: %+v, %v", fence, err)
	}
}

// The short-cutoff arithmetic is owned by the pure control-transaction test in
// internal/workspaces. This test proves the real stores are wired to that
// owner: a canceled observer still reaches the callback on a live, detached
// scheduling context bounded by the helper's original deadline.
func SchedulingReplayRetainsOriginalDeadlineAfterObserverCancellation(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	fixture := recoveryfixture.NewRecoveryFixture(t)
	request := workspaceretry.Request(t, fixture, workspace.OperationForget)
	operation := recoveryfixture.OpenSelectionOperation(t, fixture, request)
	intent, err := fixture.Resource.ForgetIntent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	purpose := workspacebinding.ForgetPurpose(intent)
	if _, err = fixture.Resource.AssociateOperation(t.Context(), purpose, request); err != nil {
		t.Fatal(err)
	}
	before := captureWorkspaceSchedulingIdentity(t, fixture, purpose, operation)
	subject, err := workspacebinding.ForgetSubject(intent)
	if err != nil {
		t.Fatal(err)
	}
	var commands, callbacks atomic.Int32
	deps := workspacecase.Inputs{SupervisorOptions: pueue.Options{ObservationTimeout: time.Hour, Observer: func(queueprotocol.CommandEvent) { commands.Add(1) }}}
	observer, cancelObserver := context.WithCancel(t.Context())
	cancelObserver()
	barrier := errors.New("stop before submission")
	beforeSubmit := detachedOriginalDeadlineBarrier(t, request.OperationID, &callbacks, barrier)
	scheduled, err := workspacesubmission.ScheduleOperation(observer, fixture.Store, fixture.Resource, bind(deps), workspacesubmission.OperationSpec{Purpose: purpose, Kind: workspace.OperationForget, Subject: subject, Budget: time.Hour}, beforeSubmit)
	if scheduled == nil {
		t.Fatalf("replay lost its operation: %v", err)
	}
	defer func() {
		if closeErr := workspacesubmission.CloseOperation(scheduled); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if !errors.Is(err, barrier) || callbacks.Load() != 1 || !errors.Is(observer.Err(), context.Canceled) {
		t.Fatalf("replay did not reach the submission barrier exactly once: err=%v callbacks=%d observer=%v", err, callbacks.Load(), observer.Err())
	}
	if after := captureWorkspaceSchedulingIdentity(t, fixture, purpose, scheduled); after != before {
		t.Fatalf("replay replaced its original request or purpose mapping: before=%+v after=%+v", before, after)
	}
	if _, err = scheduled.Receipt(t.Context()); !task.RecordAbsent(err) || commands.Load() != 0 {
		t.Fatalf("replay submitted before its barrier: commands=%d receipt err=%v", commands.Load(), err)
	}
}

func detachedOriginalDeadlineBarrier(t *testing.T, operationID string, callbacks *atomic.Int32, barrier error) func(context.Context, *workspaceoperation.Operation) error {
	t.Helper()
	return func(ctx context.Context, replayed *workspaceoperation.Operation) error {
		callbacks.Add(1)
		deadline, bounded := ctx.Deadline()
		if ctx.Err() != nil || !bounded || !deadline.Equal(replayed.Deadline()) || replayed.Request().OperationID != operationID {
			t.Errorf("replay did not run on its detached original-deadline context: err=%v deadline=%v bounded=%t operation=%s", ctx.Err(), deadline, bounded, replayed.Request().OperationID)
		}
		return barrier
	}
}

type workspaceSchedulingIdentity struct {
	request   string
	reference workspace.OperationReference
}

func captureWorkspaceSchedulingIdentity(t *testing.T, fixture *recoveryfixture.RecoveryFixture, purpose string, operation *workspaceoperation.Operation) workspaceSchedulingIdentity {
	t.Helper()
	request, err := controlrecord.MarshalCanonical(operation.Request())
	if err != nil {
		t.Fatal(err)
	}
	reference, err := fixture.Resource.AssociatedOperation(t.Context(), purpose)
	if err != nil {
		t.Fatal(err)
	}
	return workspaceSchedulingIdentity{request: string(request), reference: reference}
}

// loadWorkspaceSchedulingIdentity reads the stored identity through a handle
// that is released before the caller schedules a replay on the same operation.
func loadWorkspaceSchedulingIdentity(t *testing.T, fixture *recoveryfixture.RecoveryFixture, purpose string) workspaceSchedulingIdentity {
	t.Helper()
	original, err := workspaceoperation.LoadOperation(t.Context(), fixture.Store, guardianfixture.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := original.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	return captureWorkspaceSchedulingIdentity(t, fixture, purpose, original)
}

func ScheduleOperationExpiredReplayOnlyClosesOriginalHelper(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	fixture := recoveryfixture.NewRecoveryFixture(t)
	supervisor, _ := terminalfixture.NewSupervisor(t, fixture.Store)
	intent := forgetcontract.ForgetIntent{
		SchemaVersion: task.SchemaVersion, WorkspaceID: fixture.Resource.Request().WorkspaceID,
		OperationID: guardianfixture.TaskID, BudgetNanos: int64(time.Minute), Deadline: time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano),
	}
	if err := fixture.Resource.RecordForgetIntent(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
	seedWorkspaceForgetPurposeWithoutResourceReference(t, fixture, intent, supervisor.Binding())
	purpose := workspacebinding.ForgetPurpose(intent)
	subject, err := workspacebinding.ForgetSubject(intent)
	if err != nil {
		t.Fatal(err)
	}
	before := loadWorkspaceSchedulingIdentity(t, fixture, purpose)
	var commands, callbacks atomic.Int32
	sentinel := errors.New("expired replay reached submission")
	deps := workspacecase.Inputs{
		RunnerExecutable: launchfixture.Executable(t), InitialSupervisorExecutable: supervisor.Binding().ClientExecutable,
		SupervisorOptions: pueue.Options{Observer: func(queueprotocol.CommandEvent) { commands.Add(1) }},
	}
	beforeSubmit := func(context.Context, *workspaceoperation.Operation) error {
		callbacks.Add(1)
		return sentinel
	}
	for _, budget := range []time.Duration{time.Minute, 2 * time.Hour} {
		t.Run(budget.String(), func(t *testing.T) {
			observer, cancelObserver := context.WithCancel(t.Context())
			cancelObserver()
			scheduled, scheduleErr := workspacesubmission.ScheduleOperation(observer, fixture.Store, fixture.Resource, bind(deps), workspacesubmission.OperationSpec{Purpose: purpose, Kind: workspace.OperationForget, Subject: subject, Budget: budget}, beforeSubmit)
			if scheduled == nil {
				t.Fatalf("expired replay with budget %s lost its operation: %v", budget, scheduleErr)
			}
			t.Cleanup(func() {
				if closeErr := workspacesubmission.CloseOperation(scheduled); closeErr != nil {
					t.Error(closeErr)
				}
			})
			verifyExpiredWorkspaceReplay(t, fixture, scheduled, purpose, intent.Deadline, before)
			if scheduleErr != nil || callbacks.Load() != 0 || commands.Load() != 0 {
				t.Fatalf("expired replay with budget %s did control work beyond closing: err=%v callbacks=%d commands=%d", budget, scheduleErr, callbacks.Load(), commands.Load())
			}
		})
	}
}

func verifyExpiredWorkspaceReplay(t *testing.T, fixture *recoveryfixture.RecoveryFixture, scheduled *workspaceoperation.Operation, purpose, deadline string, before workspaceSchedulingIdentity) {
	t.Helper()
	if after := captureWorkspaceSchedulingIdentity(t, fixture, purpose, scheduled); after != before || scheduled.Request().Deadline != deadline {
		t.Fatalf("expired replay changed its request, mapping, or deadline: before=%+v after=%+v deadline=%s", before, after, scheduled.Request().Deadline)
	}
	fence, err := scheduled.ReadLifetimeUnlaunchedContext(t.Context())
	if err != nil || fence == nil || fence.Deadline != deadline {
		t.Fatalf("expired replay did not fence the original expiry: fence=%+v err=%v", fence, err)
	}
	_, err = scheduled.SubmissionPermit(t.Context())
	causeassert.Require(t, "expired replay reopened submission", err, lifetimerecord.ErrLifetimeUnlaunched)
	if _, err = workspaceclosure.OperationClosed(t.Context(), scheduled); err != nil {
		t.Fatalf("expired replay did not leave a closed-operation proof: %v", err)
	}
}

func ExplicitForgetRecoversExpiredUncreatedFirstHelper(t *testing.T, bind workspacecase.Bind) {
	t.Helper()
	for _, associated := range []bool{false, true} {
		t.Run(map[bool]string{false: "before-request", true: "before-resource-reference"}[associated], func(t *testing.T) { verifyExpiredFirstWorkspaceForgetRecovery(t, bind, associated) })
	}
}

func verifyExpiredFirstWorkspaceForgetRecovery(t *testing.T, bind workspacecase.Bind, associated bool) {
	t.Helper()
	fixture := recoveryfixture.NewRecoveryFixture(t)
	supervisor, _ := terminalfixture.NewSupervisor(t, fixture.Store)
	intent := forgetcontract.ForgetIntent{
		SchemaVersion: task.SchemaVersion, WorkspaceID: fixture.Resource.Request().WorkspaceID,
		OperationID: guardianfixture.TaskID, BudgetNanos: int64(time.Minute), Deadline: time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano),
	}
	if err := fixture.Resource.RecordForgetIntent(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
	if associated {
		seedWorkspaceForgetPurposeWithoutResourceReference(t, fixture, intent, supervisor.Binding())
	}
	deps := workspacecase.Inputs{RunnerExecutable: launchfixture.Executable(t), InitialSupervisorExecutable: supervisor.Binding().ClientExecutable}
	operationID, handled, err := workspaceforget.ReconcileForgetOperation(t.Context(), fixture.Store, fixture.Resource, bind(deps), true, time.Minute)
	if !handled || !workspacepending.PendingError(err) || operationID == "" {
		t.Fatalf("explicit retry could not advance an expired uncreated first helper: id=%s handled=%t err=%v", operationID, handled, err)
	}
	first, err := fixture.Resource.AssociatedOperation(t.Context(), workspacebinding.ForgetPurpose(intent))
	if err != nil || first.OperationID == operationID {
		t.Fatalf("explicit retry did not retire the original first attempt: %+v err=%v", first, err)
	}
	operation, err := workspaceoperation.LoadOperation(t.Context(), fixture.Store, first.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	fence, err := operation.ReadLifetimeUnlaunchedContext(t.Context())
	if err != nil || fence.Deadline != intent.Deadline || operation.Request().Deadline != intent.Deadline {
		t.Fatalf("explicit retry renewed or launched the expired original: fence=%+v err=%v", fence, err)
	}
}

func seedWorkspaceForgetPurposeWithoutResourceReference(t *testing.T, fixture *recoveryfixture.RecoveryFixture, intent forgetcontract.ForgetIntent, binding supervisorref.SupervisorRef) {
	t.Helper()
	subject, err := workspacebinding.ForgetSubject(intent)
	if err != nil {
		t.Fatal(err)
	}
	request := recoveryfixture.RecoveryOperationRequest(t, fixture, guardianfixture.TaskID, workspace.OperationForget, subject)
	request.Deadline, request.Supervisor = intent.Deadline, binding
	operation, err := workspaceoperation.OpenOperation(t.Context(), fixture.Store, request)
	if err != nil {
		t.Fatal(err)
	}
	_, associateErr := fixture.Resource.AssociateOperation(t.Context(), workspacebinding.ForgetPurpose(intent), request)
	if err = errors.Join(associateErr, operation.Close()); err != nil {
		t.Fatal(err)
	}
	ids, err := fixture.Resource.OperationIDs(t.Context())
	if err != nil || len(ids) != 0 {
		t.Fatalf("fixture advanced past the interrupted resource-reference write: %v, %v", ids, err)
	}
}
