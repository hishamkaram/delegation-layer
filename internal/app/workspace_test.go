package app

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/guardianworkspace"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/admissionreplay"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/attachment"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/capturescenario"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/cleanupretry"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/continuationworkspace"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/dispatchworkspace"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/operationdeadline"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/operationproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/operationqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/provisioncase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/responseclock"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/stagedreplay"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/submissionclaim"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskprojection"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/usecleanup"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/usewatch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspacecase"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacecommand"
	"github.com/hishamkaram/delegation-layer/internal/app/workspaceobservation"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacewatch"
	"github.com/hishamkaram/delegation-layer/internal/config"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
	taskdispatchrequest "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	taskdispatchresult "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	taskdispatchscope "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

// bindWorkspaceRuntime owns the real app dependencies for these integration
// cases. Keep the invocation here so scenarios never rebuild native routing,
// select an interpreter or acquire a store on behalf of the application.
func bindWorkspaceRuntime(in workspacecase.Inputs) submission.OperationOptions {
	return workspaceRuntimeOptions(workspaceFixtureDependencies(in))
}

func workspaceFixtureDependencies(in workspacecase.Inputs) Dependencies {
	return Dependencies{
		ResourceChecker: resourcecheck.Clear(), InitialSupervisorExecutable: in.InitialSupervisorExecutable,
		RunnerExecutable: in.RunnerExecutable, SupervisorOptions: in.SupervisorOptions, Environment: in.Environment,
	}
}

func TestWorkspaceSubmissionClaimsItsGuardOnlyAfterTheGateProves(t *testing.T) {
	submissionclaim.SubmissionClaimsItsGuardOnlyAfterTheGateProves(t, bindWorkspaceRuntime)
}

func TestWorkspaceSubmissionReturnsAFailedClaim(t *testing.T) {
	submissionclaim.SubmissionReturnsAFailedClaim(t, bindWorkspaceRuntime)
}

func TestWorkspaceSubmissionRecoversAGuardClaimedAfterItsCheck(t *testing.T) {
	submissionclaim.SubmissionRecoversAGuardClaimedAfterItsCheck(t, bindWorkspaceRuntime)
}

func TestWorkspaceSubmissionLostClaimPreservesLeaseCleanup(t *testing.T) {
	submissionclaim.SubmissionLostClaimPreservesLeaseCleanup(t, bindWorkspaceRuntime)
}

func TestWorkspaceCleanupResumesExistingStagedHelper(t *testing.T) {
	stagedreplay.CleanupResumesExistingStagedHelper(t, bindWorkspaceRuntime)
}

func TestWorkspaceSchedulingSurvivesObserverCancellationAfterAdd(t *testing.T) {
	operationdeadline.SchedulingSurvivesObserverCancellationAfterAdd(t, bindWorkspaceRuntime)
}

func TestWorkspaceSchedulingExpiredReplayOnlyClosesOriginalHelper(t *testing.T) {
	operationdeadline.SchedulingExpiredReplayOnlyClosesOriginalHelper(t, bindWorkspaceRuntime)
}

func TestWorkspaceRunningHelperObservationDoesNotContactSupervisor(t *testing.T) {
	operationdeadline.RunningHelperObservationDoesNotContactSupervisor(t, bindWorkspaceRuntime)
}

func TestWorkspaceVerificationBeforeAuthorizationIsNotIndexed(t *testing.T) {
	operationdeadline.VerificationBeforeAuthorizationIsNotIndexed(t, bindWorkspaceRuntime)
}

func TestWorkspaceExpiredFirstForgetCreatesOnlyMetadataAndFence(t *testing.T) {
	operationdeadline.ExpiredFirstForgetCreatesOnlyMetadataAndFence(t, bindWorkspaceRuntime)
}

func TestWorkspaceSchedulingReplayRetainsOriginalDeadlineAfterObserverCancellation(t *testing.T) {
	operationdeadline.SchedulingReplayRetainsOriginalDeadlineAfterObserverCancellation(t, bindWorkspaceRuntime)
}

func TestWorkspaceScheduleOperationExpiredReplayOnlyClosesOriginalHelper(t *testing.T) {
	operationdeadline.ScheduleOperationExpiredReplayOnlyClosesOriginalHelper(t, bindWorkspaceRuntime)
}

func TestWorkspaceExplicitForgetRecoversExpiredUncreatedFirstHelper(t *testing.T) {
	operationdeadline.ExplicitForgetRecoversExpiredUncreatedFirstHelper(t, bindWorkspaceRuntime)
}

func TestWorkspaceCleanupRetryKeepsHelperWhoseResultProofFailed(t *testing.T) {
	cleanupretry.CleanupRetryKeepsHelperWhoseResultProofFailed(t, bindWorkspaceRuntime)
}

func TestWorkspaceVerificationRecoversObligationAfterReservationCrash(t *testing.T) {
	capturescenario.VerificationRecoversObligationAfterReservationCrash(t, bindWorkspaceRuntime)
}

func TestWorkspaceVerificationRecoveryRejectsAnotherResourceOrReservation(t *testing.T) {
	capturescenario.VerificationRecoveryRejectsAnotherResourceOrReservation(t, bindWorkspaceRuntime)
}

func TestWorkspaceObligationRecoveryRejectsUnknownAuthorization(t *testing.T) {
	capturescenario.ObligationRecoveryRejectsUnknownAuthorization(t, bindWorkspaceRuntime)
}

func TestWorkspaceCanceledWatchDoesNotBeginCaptureReplay(t *testing.T) {
	capturescenario.CanceledWatchDoesNotBeginCaptureReplay(t, bindWorkspaceRuntime)
}

func TestWorkspaceClosedVerificationCaptureSurvivesObserverCancellationDuringReplay(t *testing.T) {
	capturescenario.ClosedVerificationCaptureSurvivesObserverCancellationDuringReplay(t, bindWorkspaceRuntime)
}

func TestWorkspaceCaptureReplaysReceiptBeforeAcceptingResult(t *testing.T) {
	capturescenario.CaptureReplaysReceiptBeforeAcceptingResult(t, bindWorkspaceRuntime)
}

func TestWorkspaceMissingInspectionRecoveryRetainsAdmission(t *testing.T) {
	admissionreplay.MissingInspectionRecoveryRetainsAdmission(t, bindWorkspaceRuntime)
}

func workspaceContinuationOptions() taskdispatchscope.DispatchOptions {
	return dispatchOptions(Dependencies{ResourceChecker: resourcecheck.Clear()}, false)
}

func admissionRequest(values commandinput.Values) taskdispatchrequest.DispatchRequest {
	return dispatchRequest(Arguments{Values: values}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment())
}

func captureWorkspaceRuntime() submission.OperationOptions {
	return workspaceRuntimeOptions(Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment())
}

func TestOrdinaryContinuationDoesNotOpenWorkspaceStore(t *testing.T) {
	continuationworkspace.OrdinaryContinuationDoesNotOpenWorkspaceStore(t, workspaceContinuationOptions)
}

func TestManagedContinuationRejectsReleasedWorkspaceBeforeCwdAccess(t *testing.T) {
	continuationworkspace.ManagedContinuationRejectsReleasedWorkspaceBeforeCwdAccess(t, workspaceContinuationOptions)
}

func TestManagedContinuationDoesNotStealWorkspaceUseOwner(t *testing.T) {
	continuationworkspace.ManagedContinuationDoesNotStealWorkspaceUseOwner(t, workspaceContinuationOptions)
}

func TestInitialWorkspaceAttachRetainsAdmissionDigest(t *testing.T) {
	attachment.InitialWorkspaceAttachRetainsAdmissionDigest(t, admissionRequest)
}

func TestWorkspaceReservationClosureBeforeTaskCreationDoesNotAwaitOutcome(t *testing.T) {
	capturescenario.WorkspaceReservationClosureBeforeTaskCreationDoesNotAwaitOutcome(t, bindWorkspaceRuntime)
}

func TestManagedWorkspaceRejectsCustomRunnerBeforeResourceCreation(t *testing.T) {
	dispatchworkspace.ManagedWorkspaceRejectsCustomRunnerBeforeResourceCreation(t, admissionRequest, captureWorkspaceRuntime)
}

func TestOrdinaryNonGitDispatchIgnoresPlainWorkspaceMarker(t *testing.T) {
	dispatchworkspace.OrdinaryNonGitDispatchIgnoresPlainWorkspaceMarker(t, admissionRequest, captureWorkspaceRuntime)
}

func TestWorkspaceWatchDeadlineRemainsPending(t *testing.T) {
	store, resource := resourcefixture.NewResource(t)
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	err := workspacewatch.Watch(ctx, store, resource, workspaceRuntimeOptions(Dependencies{}), "", time.Second)
	if !errors.Is(err, workspace.ErrPending) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("observer deadline became an operation failure: %v", err)
	}
	result := commandOutcome(workspacecommand.Response(ctx, store, resource, "", controlresponse.New("workspace"), err))
	if result.code != 3 || result.response.Workspace == nil || result.response.Workspace.NextAction != "watch_workspace" {
		t.Fatalf("observer deadline did not retain the workspace: %+v", result)
	}
}

func TestManagedTaskWorkspaceFailureReportsTypedCause(t *testing.T) {
	store, original, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, original)
	request, metadata, err := original.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	clonedRequest, clonedMetadata := *request, *metadata
	clonedRequest.TaskID = strings.Repeat("d", 32)
	clonedMetadata.TaskID = clonedRequest.TaskID
	clonedRequest.Workspace = &taskworkspace.WorkspaceBinding{
		ID: strings.Repeat("e", 32), Reservation: 1,
		RequestSHA256: taskdigest.ComputeSHA256([]byte("missing workspace")), BudgetNanos: int64(time.Minute),
	}
	td, err := store.CreateTask(clonedRequest.TaskID, &clonedRequest, []byte("brief"), &clonedMetadata)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	result := responseclock.Run(t, func() commandResult {
		observed := commandResult{response: controlresponse.New("status")}
		fillRecordedTaskContext(store, td, os.Environ(), &observed)
		return observed
	})
	if result.code != 0 || result.response.Workspace == nil || result.response.Workspace.ReasonCode != "workspace_wake_state_unavailable" || result.response.Workspace.NextAction != "stop_and_report" {
		t.Fatalf("workspace failure lost its cause or changed task authority: %+v", result)
	}
	if code := workspaceobservation.Reason("describe", errors.Join(context.DeadlineExceeded, taskfault.ErrIdentityMismatch)); code != "workspace_describe_identity_mismatch" {
		t.Fatalf("deadline hid a concrete workspace identity fault: %s", code)
	}
}

func TestWorkspaceStatusDoesNotWaitForActiveUseOwner(t *testing.T) {
	store, resource := resourcefixture.NewResource(t)
	owner, err := resource.AcquireUseOwner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	result := workspaceCommand(Arguments{Values: commandinput.Values{Root: store.Root, WorkspaceOptions: commandinput.WorkspaceOptions{WorkspaceAction: "status", WorkspaceID: resource.Request().WorkspaceID}, Watch: time.Minute}}, Dependencies{})
	if result.code != 3 || result.response.Workspace == nil || result.response.Workspace.NextAction != "watch_workspace" {
		t.Fatalf("active workspace owner became a status failure: %+v", result)
	}
}

func TestWorkspaceBusyMutationRequiresExactActionRetry(t *testing.T) {
	for _, action := range []string{"exec", "release", "forget"} {
		t.Run(action, func(t *testing.T) {
			store, resource := resourcefixture.NewResource(t)
			owner, err := resource.AcquireUseOwner(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if releaseErr := owner.Release(); releaseErr != nil {
					t.Error(releaseErr)
				}
			})
			result := responseclock.Run(t, func() commandResult {
				return workspaceCommand(Arguments{Values: commandinput.Values{Root: store.Root, WorkspaceOptions: commandinput.WorkspaceOptions{WorkspaceAction: action, WorkspaceID: resource.Request().WorkspaceID}}}, Dependencies{ResourceChecker: resourcecheck.Clear()})
			})
			response := result.response.Workspace
			if result.code != 3 || response == nil || response.ReasonCode != "requested_action_not_authorized" || response.NextAction != "retry_"+action || response.OperationID != "" || response.Operation != nil {
				t.Fatalf("busy mutation was acknowledged as accepted: %+v", result)
			}
		})
	}
}

func TestWorkspaceUncertainLoadPreservesRequestedIDs(t *testing.T) {
	operationproof.UncertainLoadPreservesRequestedIDs(t, func(argv []string) (commandinput.Values, error) { a, err := ParseArguments(argv); return a.Values, err })
}

func TestWorkspaceStatusWithholdsOperationWhoseResultProofFailed(t *testing.T) {
	operationproof.StatusWithholdsOperationWhoseResultProofFailed(t, func() submission.OperationOptions { return workspaceRuntimeOptions(Dependencies{}) })
}

func TestWorkspaceBusyIsWithheldBesideUncertainResponse(t *testing.T) {
	operationproof.BusyIsWithheldBesideUncertainResponse(t, func(v commandinput.Values) commandcapture.Result {
		r := responseclock.Run(t, func() commandResult {
			return workspaceCommand(Arguments{Values: v}, Dependencies{ResourceChecker: resourcecheck.Clear()})
		})
		return commandcapture.Of(r.response, r.code, r.err)
	})
}

func TestWorkspaceStatusKeepsWatchingWhileTheSupervisorStarts(t *testing.T) {
	capturescenario.StatusKeepsWatchingWhileTheSupervisorStarts(t, bindWorkspaceRuntime)
}

func TestWorkspaceUncertainStatusWithholdsSameCapture(t *testing.T) {
	capturescenario.UncertainStatusWithholdsSameCapture(t, bindWorkspaceRuntime)
}

func projectRecordedWorkspace(t *testing.T) taskprojection.Project {
	return func(store *taskdir.Store, td *taskdir.TaskDir, env []string, before commandcapture.Result) commandcapture.Result {
		return responseclock.Run(t, func() commandcapture.Result {
			r := commandOutcome(before.Response, before.Code, before.Err)
			fillRecordedTaskContext(store, td, env, &r)
			return commandcapture.Of(r.response, r.code, r.err)
		})
	}
}

func TestManagedTaskStatusProjectsItsOwnCaptureAcrossSuccessorUse(t *testing.T) {
	taskprojection.SuccessorCapture(t, projectRecordedWorkspace(t))
}

func TestManagedTaskWorkspaceViewDeadlineRemainsUndetermined(t *testing.T) {
	taskprojection.ExpiredView(t, projectRecordedWorkspace(t))
}

// Public status and collect of a committed managed task keep their task
// envelope when their own bounded workspace view expires behind another holder
// of the workspace control lock; the unobserved workspace stays undetermined.
func TestManagedPublicTaskWorkspaceViewDeadlineRemainsUndetermined(t *testing.T) {
	for _, observer := range []struct {
		name    string
		observe func(Arguments) commandResult
	}{
		{name: "status", observe: func(a Arguments) commandResult {
			return status(a, Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ()})
		}},
		{name: "collect", observe: func(a Arguments) commandResult {
			return collect(a, Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ()}.storeDependencies())
		}},
	} {
		t.Run(observer.name, func(t *testing.T) {
			taskprojection.PublicDeadline(t, func(v commandinput.Values) commandcapture.Result {
				r := responseclock.Run(t, func() commandResult { return observer.observe(Arguments{Values: v}) })
				return commandcapture.Of(r.response, r.code, r.err)
			})
		})
	}
}

func TestWorkspaceRecoveryDoesNotHideFaultJoinedWithBusy(t *testing.T) {
	usecleanup.JoinedBusy(t, func(ctx context.Context, s *taskdir.Store, td *taskdir.TaskDir) error {
		return wakeManagedTaskWorkspace(ctx, s, td, []string{})
	}, func(s *taskdir.Store, td *taskdir.TaskDir) error {
		return guardianworkspace.Reconcile(s, runnerargs.Values{TaskID: td.TaskID}, guardianRuntime(Dependencies{Environment: []string{}}).Workspace)
	})
}

func TestWorkspaceWatchReturnsUseFaultJoinedWithPending(t *testing.T) {
	usewatch.Watcher(bindWorkspaceRuntime).WatchReturnsUseFaultJoinedWithPending(t)
}

func TestWorkspaceWatchPendingOnlyExpiresAsPending(t *testing.T) {
	usewatch.Watcher(bindWorkspaceRuntime).WatchPendingOnlyExpiresAsPending(t)
}

func TestWorkspaceWatchCancellationDuringPollIsNotPending(t *testing.T) {
	usewatch.Watcher(bindWorkspaceRuntime).WatchCancellationDuringPollIsNotPending(t)
}

func TestWorkspaceObserveStopsBeforeSelectedOperationOnUseFault(t *testing.T) {
	usewatch.Watcher(bindWorkspaceRuntime).ObserveStopsBeforeSelectedOperationOnUseFault(t)
}

func TestWorkspaceObservePendingOnlyReachesSelectedOperation(t *testing.T) {
	usewatch.Watcher(bindWorkspaceRuntime).ObservePendingOnlyReachesSelectedOperation(t)
}

func dispatchProvisionFixture(fixture operationqueue.Fixture, d provisioncase.Attempt) taskdispatchresult.DispatchResult {
	deps := workspaceFixtureDependencies(fixture.Inputs)
	options := dispatchOptions(deps, false)
	options.Workspace = fixture.Options
	options.Workspace.Runtime = d.Runtime
	options.OpenStore = func(root string, create bool) (*taskdir.Store, error) {
		store, err := openStore(root, deps.storeDependencies(), create)
		if err == nil && d.Fault != nil {
			store.SetFaultInjector(d.Fault)
		}
		return store, err
	}
	return tasklifecycle.Dispatch(dispatchRequest(Arguments{Values: commandinput.Values{Root: fixture.Lineage.Store.Root, Cwd: fixture.Lineage.Main, TaskID: d.TaskID, Provider: "codex:exec", WorkspaceOptions: commandinput.WorkspaceOptions{Isolation: "git-worktree", WorkspaceBudget: d.Budget}, BriefBytes: []byte("bounded task"), Config: taskrequest.TaskConfig{Permission: config.ModeReadOnly, Budget: "1m"}}}, deps.withCapturedEnvironment()), options)
}

func TestManagedDispatchProvisionPendingSurvivesPublicProjection(t *testing.T) {
	provisionDriver().ProvisionPendingSurvivesPublicProjection(t)
}

func TestManagedDispatchObservationDeadlineReachesPublicJSON(t *testing.T) {
	provisionDriver().ObservationDeadlineReachesPublicJSON(t)
}

func TestManagedDispatchObservationDeadlineWithExplicitIDStaysUnknown(t *testing.T) {
	provisionDriver().ObservationDeadlineWithExplicitIDStaysUnknown(t)
}

func TestManagedDispatchObservationDeadlineKeepsJoinedFault(t *testing.T) {
	provisionDriver().ObservationDeadlineKeepsJoinedFault(t)
}

func TestManagedDispatchAbortKeepsOwnerFaultJoinedWithPending(t *testing.T) {
	provisionDriver().AbortKeepsOwnerFaultJoinedWithPending(t)
}

func TestManagedDispatchAbortPendingOnlyStaysSuppressed(t *testing.T) {
	provisionDriver().AbortPendingOnlyStaysSuppressed(t)
}

func provisionDriver() provisioncase.Driver {
	return provisioncase.Driver{Bind: bindWorkspaceRuntime, Dispatch: dispatchProvisionFixture, Project: func(observed taskdispatchresult.DispatchResult) commandcapture.Result {
		r := dispatchCommandResult(observed)
		return commandcapture.Of(r.response, r.code, r.err)
	}}
}
