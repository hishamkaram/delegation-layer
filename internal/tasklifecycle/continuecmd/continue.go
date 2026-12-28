package continuecmd

import (
	"context"

	admissioncontinuation "github.com/hishamkaram/delegation-layer/internal/admission/continuation"
	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	admissionworkspaceruntime "github.com/hishamkaram/delegation-layer/internal/admission/workspaceruntime"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorguard"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorinput"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorworkspace"
)

func Continue(request dispatchrequest.DispatchRequest, options ContinuationOptions) (result ContinuationResult) {
	return ContinueContext(context.Background(), request, options)
}

func ContinueContext(ctx context.Context, request dispatchrequest.DispatchRequest, options ContinuationOptions) (result ContinuationResult) {
	if err := successorguard.Validate(request, options.PredecessorGuard, options.SuccessorTaskID); err != nil {
		return continuationFailure(result, ContinueValidation, "validate-continuation", err)
	}
	if options.SuccessorTaskID != "" {
		if err := recordid.ValidateTaskID(options.SuccessorTaskID); err != nil {
			return continuationFailure(result, ContinueValidation, "validate-continuation", err)
		}
	}
	root, err := statepath.ResolveRoot(request.Root)
	if err != nil {
		return continuationFailure(result, ContinueResolveRoot, "resolve-state-root", err)
	}
	result.Root = root
	predecessor, meta, brief, err := successorinput.LoadForAdmission(ctx, root, &request, options.Dispatch, options.PredecessorGuard)
	if err != nil {
		return continuationFailure(result, ContinueLoadPredecessor, "load-predecessor", err)
	}
	result.RootID = predecessor.RootID
	brief, err = successorinput.Brief(request, brief)
	if err != nil {
		return continuationFailure(result, ContinueValidation, "validate-request", err)
	}
	result.Resources, err = options.Dispatch.CheckContinuationResources(ctx, request.Selection, root)
	if err != nil {
		return continuationFailure(result, ContinueResources, "check-resources", err)
	}
	result.Workspace, err = successorworkspace.PrepareContinuationWorkspaceContext(ctx, root, options.Dispatch, *predecessor, options.SuccessorTaskID)
	if err != nil {
		return continuationFailure(result, ContinueWorkspace, "prepare-workspace", err)
	}
	successor, prepared := prepareContinuationSuccessor(request, options, predecessor, meta, brief, result)
	result = prepared
	if result.Failure != nil {
		return result
	}
	if options.Dispatch.ContinuationProfiles == nil {
		return continuationFailure(result, ContinueValidation, "validate-continuation", task.ErrEvidenceFault)
	}
	options.Dispatch.Creation.Admission.Profiles = options.Dispatch.ContinuationProfiles(*meta, options.Dispatch.Creation.Admission.Profiles.Environment())
	prior, source, err := successorinput.LoadPrior(ctx, root, predecessor.TaskID, options.Dispatch)
	if err != nil {
		return continuationFailure(result, ContinueSession, "load-continuation-session", err)
	}
	result.SessionSource = source
	successorID, err := continuationSuccessorID(options.SuccessorTaskID)
	if err != nil {
		return continuationFailure(result, ContinueGenerateID, "generate-task-id", err)
	}
	successorRecord, err := admissionrequest.BuildRequest(predecessor.RootID, successorID, successor.Provider, successor.Cwd, successor.Config, successor.BriefBytes, prior)
	if err != nil {
		return continuationFailure(result, ContinueValidation, "validate-continuation", err)
	}
	successorRecord.Origin = successor.Origin.Clone()
	successorRecord.ConnectorContext = successor.ConnectorContext.Clone()
	if _, err = admissioncontinuation.ValidateContinuation(options.Dispatch.StaticAdmission(), root, *predecessor, *meta, prior, admissioncontinuation.ContinuationCandidate{Request: successorRecord}); err != nil {
		return continuationFailure(result, ContinueValidation, "validate-continuation", err)
	}
	successor.GeneratedTaskID = successorID
	return continueAdmittedContext(ctx, successor, options, predecessor, meta, result)
}

func continuationSuccessorID(requested string) (string, error) {
	if requested != "" {
		return requested, recordid.ValidateTaskID(requested)
	}
	return randomid.NewTaskID()
}

// continueAdmittedContext dispatches the successor in the caller's captured launch
// scope, which owns the new task's provider profile, supervisor control, and
// maintenance. The predecessor's records decide only compatibility.
func continueAdmittedContext(ctx context.Context, successor dispatchrequest.DispatchRequest, options ContinuationOptions, predecessor *taskspec.TaskRecord, meta *taskmeta.MetaRecord, result ContinuationResult) ContinuationResult {
	options.Dispatch.Creation, successor.Selection = successorscope.ForCreation(options.Dispatch.Creation, successor.Selection, result.Root, meta)
	options.Dispatch.Workspace.Runtime = admissionworkspaceruntime.NewWorkspaceRuntime(options.Dispatch.Creation.Admission.Supervisor)
	dispatched := tasklifecycle.DispatchContext(ctx, successor, options.Dispatch)
	result.Dispatch = &dispatched
	result.PredecessorID, result.Runner = predecessor.TaskID, successor.Selection.Runner
	if dispatched.Creation != nil && dispatched.Creation.Supervisor != nil {
		saved := *dispatched.Creation.Supervisor
		result.Supervisor = &saved
	} else if successor.Selection.SavedSupervisor != nil {
		saved := *successor.Selection.SavedSupervisor
		result.Supervisor = &saved
	} else if successor.Selection.ConfigPath != "" {
		result.Supervisor = &supervisorref.SupervisorRef{ConfigPath: successor.Selection.ConfigPath}
	}
	return result
}

func continuationFailure(result ContinuationResult, phase ContinuationPhase, stage string, err error) ContinuationResult {
	result.Phase, result.Failure = phase, admissionfailure.WithStage(stage, err)
	return result
}

func prepareContinuationSuccessor(request dispatchrequest.DispatchRequest, options ContinuationOptions, predecessor *taskspec.TaskRecord, meta *taskmeta.MetaRecord, brief []byte, result ContinuationResult) (dispatchrequest.DispatchRequest, ContinuationResult) {
	var err error
	result.Mode, err = admissioncontinuation.ContinuationProviderMode(options.Dispatch.Catalog, predecessor.Provider)
	if err != nil {
		return dispatchrequest.DispatchRequest{}, continuationFailure(result, ContinueProvider, "", err)
	}
	if err = successorrequest.ValidateContinuationMetadata(result.Root, request.Selection, meta); err != nil {
		return dispatchrequest.DispatchRequest{}, continuationFailure(result, ContinueValidation, "validate-continuation", err)
	}
	successor, err := successorrequest.BuildContinuationRequest(request, result.Root, predecessor, meta, brief)
	if err != nil {
		return dispatchrequest.DispatchRequest{}, continuationFailure(result, ContinueRunner, "resolve-continuation-runner", err)
	}
	result.InteractionMode = interactionmode.Of(successor.Config.Interactive)
	return successor, result
}
