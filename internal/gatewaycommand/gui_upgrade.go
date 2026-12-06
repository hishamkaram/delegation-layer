package gatewaycommand

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"runtime"
	"time"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

// GUIUpgradeResumeCurrentControl accepts no caller-selected target or operation.
type GUIUpgradeResumeCurrentControl interface {
	ResumeRetainedGUIUpgradeCurrent(context.Context, gatewayservice.GUIUpgradeResumeCurrentRequest) (gatewayservice.GUIUpgradeResult, error)
}

// GUIUpgradeInvocationObserver exposes passive owner facts without effecting controls.
type GUIUpgradeInvocationObserver interface {
	ObserveGUIUpgradeInvocation(context.Context, gatewayservice.GUIUpgradeInvocationComparison) (gatewayservice.GUIUpgradeInvocationObservation, error)
}

// GUIUpgradeProgressObserver reads journal progress without effecting controls.
type GUIUpgradeProgressObserver interface {
	ObserveGUIUpgradeProgress(context.Context, gatewayservice.GUIUpgradeInvocationComparison) (gatewayservice.GUIUpgradeInvocationObservation, error)
}

type guiObservationReader func(context.Context, gatewayservice.GUIUpgradeInvocationComparison) (gatewayservice.GUIUpgradeInvocationObservation, error)

func (c invocation) configuredGUIObservation() guiObservationReader {
	if c.arguments.ObserveProgress {
		if c.dependencies.GUIUpgradeProgress != nil {
			return c.dependencies.GUIUpgradeProgress.ObserveGUIUpgradeProgress
		}
	} else if c.dependencies.GUIUpgradeObserver != nil {
		return c.dependencies.GUIUpgradeObserver.ObserveGUIUpgradeInvocation
	}
	return nil
}

func (c invocation) observeGUIInvocation(ctx context.Context, local deviceclient.LocalContextInfo, executable string, response Response) (Response, error) {
	observation := gatewayservice.GUIUpgradeInvocationObservation{State: "unobserved", ObservedAt: time.Now().UTC()}
	response.Upgrade.InvocationObservation = &observation
	read := c.configuredGUIObservation()
	if read == nil && runtime.GOOS != "darwin" {
		observation.State = "not_applicable"
		return response, nil
	}
	if err := c.guardGUIRoot(ctx, local.DelegateRoot, local.DelegateRootContext); err != nil {
		return response, err
	}
	if read == nil {
		manager, err := c.nativeServiceManager(local.DelegateExecutable)
		if err != nil {
			return response, err
		}
		read = manager.ObserveGUIUpgradeInvocation
		if c.arguments.ObserveProgress {
			read = manager.ObserveGUIUpgradeProgress
		}
	}
	comparison := gatewayservice.GUIUpgradeInvocationComparison{Profile: c.profile, Root: local.DelegateRoot, ExpectedRoot: local.DelegateRootContext, SavedSource: guiUpgradeSource(local), Executable: executable}
	observation, err := read(ctx, comparison)
	if err == nil && observation.Progress != nil {
		err = validateGUIProgressOperations(observation.Progress)
	}
	if err != nil {
		observation.State, observation.Retained, observation.Progress = "unobserved", nil, nil
	}
	response.Upgrade.InvocationObservation = &observation
	return response, err
}

// Native owns operation-reference syntax; the command boundary validates both
// references before any JSON or human presentation, without copying its parser.
func validateGUIProgressOperations(progress *gatewayservice.GUIUpgradeProgressFacts) error {
	references := []string{progress.ExpectedOperation}
	if progress.Result != nil {
		references = append(references, progress.Result.OperationID)
	}
	for _, reference := range references {
		if reference != "" {
			if _, err := pueue.ParseUpgradeOperationID(reference); err != nil {
				return errors.Join(gatewayservice.ErrGUIUpgradeRecord, err)
			}
		}
	}
	return nil
}

func guiUpgradeSource(local deviceclient.LocalContextInfo) gatewayservice.GUIUpgradeSource {
	return gatewayservice.GUIUpgradeSource{Executable: local.DelegateExecutable, Root: local.DelegateRoot, Context: local.DelegateRootContext}
}

func guiUpgradeUnknownOnly(err error) bool {
	return errors.Is(err, gatewayservice.ErrGUIUpgradeUnknown) && task.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, gatewayservice.ErrGUIUpgradeUnknown) || errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded)
	})
}

func (c invocation) requestGUIUpgrade(ctx context.Context, local deviceclient.LocalContextInfo, executable string, response Response) (bool, Response, error) {
	control := c.dependencies.GUIUpgrade
	if control == nil && runtime.GOOS != "darwin" {
		return false, response, nil
	}
	if c.dependencies.NativeMaintenance == nil {
		return true, response, errors.New("original Native upgrade invocation authority is unavailable")
	}
	if err := c.guardGUIRoot(ctx, local.DelegateRoot, local.DelegateRootContext); err != nil {
		return true, response, err
	}
	if control == nil {
		manager, err := c.nativeServiceManager(local.DelegateExecutable)
		if err != nil {
			return true, response, err
		}
		control = manager
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return true, response, gatewayservice.ErrConfiguration
	}
	request := gatewayservice.GUIUpgradeRequest{Profile: c.profile, Root: local.DelegateRoot, ExpectedRoot: local.DelegateRootContext, SavedSource: guiUpgradeSource(local), Executable: executable, Accepted: c.arguments.AcceptExecutionPolicyRemoval, Deadline: deadline}
	result, err := control.RunGUIUpgrade(ctx, request)
	return c.finishGUIUpgradeResponse(result, response, err)
}

func (c invocation) finishGUIUpgradeResponse(result gatewayservice.GUIUpgradeResult, response Response, err error) (bool, Response, error) {
	if len(result.Response) == 0 {
		if err == nil {
			err = gatewayservice.ErrGUIUpgradeRecord
		}
		if errors.Is(err, gatewayservice.ErrGUIUpgradeUnknown) && response.Upgrade != nil {
			response.Upgrade.Phase = "gui_invocation_observation"
		}
		return true, response, err
	}
	return c.decodeGUIUpgradeResult(result, response, err)
}

func (c invocation) decodeGUIUpgradeResult(result gatewayservice.GUIUpgradeResult, response Response, err error) (bool, Response, error) {
	var reply Response
	if decodeErr := json.Unmarshal(result.Response, &reply); decodeErr != nil || reply.SchemaVersion != 1 || reply.Command != "gateway" || reply.Action != "upgrade" || reply.Profile != c.profile {
		return true, response, errors.Join(err, gatewayservice.ErrGUIUpgradeRecord, decodeErr)
	}
	if validation := result.ValidateResponseMetadata(); validation != nil {
		return true, response, errors.Join(err, validation)
	}
	if result.ExitCode < 0 || result.ExitCode > 255 {
		return true, reply, errors.Join(err, gatewayservice.ErrGUIUpgradeRecord)
	}
	if err != nil {
		return true, reply, err
	}
	reply.guiExitCode = &result.ExitCode
	return true, reply, nil
}

func (c invocation) upgradeGUIChild(parent context.Context, response Response) (Response, error) {
	if c.dependencies.NativeMaintenance == nil {
		return response, gatewayservice.ErrGUIUpgradeRecord
	}
	request, err := gatewayservice.ReadGUIUpgradeRequest(c.arguments.GUIUpgradeRequest, c.profile)
	if err != nil {
		return response, err
	}
	ctx, cancel := context.WithDeadline(parent, request.Deadline)
	defer cancel()
	if err = c.validateUpgradeInvocation(ctx); err != nil {
		return response, err
	}
	if err = c.validateGUIChildIdentity(request); err != nil {
		return response, err
	}
	control := c.dependencies.GUIUpgrade
	if control == nil {
		control, err = c.nativeServiceManager(request.SavedSource.Executable)
		if err != nil {
			return response, err
		}
	}
	claim, err := control.ClaimGUIUpgrade(ctx, request)
	if err != nil {
		return response, err
	}
	reply, result, operationErr := c.executeGUIUpgrade(ctx, request, response)
	closeErr := claim.Finish(result)
	if err = closeErr; err != nil {
		return reply, errors.Join(operationErr, err)
	}
	reply.guiExitCode = &result.ExitCode
	return reply, nil
}

func (c invocation) validateGUIChildRequest(ctx context.Context, request gatewayservice.GUIUpgradeRequest) error {
	if err := c.validateGUIChildIdentity(request); err != nil {
		return err
	}
	local, err := c.dependencies.Client.ProfileMigrationSource(ctx, c.profile)
	if err != nil {
		return errors.Join(task.ErrRequestConflict, err)
	}
	if guiUpgradeSource(local) != request.SavedSource {
		return gatewayservice.NewGUIUpgradeSourceConflict(gatewayservice.GUIConflictChildSource, gatewayservice.GUIConflictSavedSourceChanged)
	}
	return c.guardGUIRoot(ctx, request.Root, request.ExpectedRoot)
}

func (c invocation) guardGUIRoot(ctx context.Context, root, expected string) (resultErr error) {
	store, err := taskdir.OpenExistingStoreMetadataContext(ctx, root, c.dependencies.Predicates)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	observed, err := store.RootTokenContext(ctx)
	if err != nil || observed != expected {
		return errors.Join(task.ErrIdentityMismatch, err)
	}
	return nil
}

func (c invocation) validateGUIChildIdentity(request gatewayservice.GUIUpgradeRequest) error {
	if request.Root != c.root || request.Profile != c.profile {
		return gatewayservice.NewGUIUpgradeSourceConflict(gatewayservice.GUIConflictChildIdentity, gatewayservice.GUIConflictScopeChanged)
	}
	if request.Accepted != c.arguments.AcceptExecutionPolicyRemoval {
		return gatewayservice.NewGUIUpgradeSourceConflict(gatewayservice.GUIConflictChildIdentity, gatewayservice.GUIConflictAcceptanceChanged)
	}
	if verifiedexec.EnvironmentValue(c.dependencies.Environment, "PATH") != request.RuntimePATH {
		return gatewayservice.NewGUIUpgradeSourceConflict(gatewayservice.GUIConflictChildIdentity, gatewayservice.GUIConflictRuntimePATHChanged)
	}
	executable, err := c.currentExecutable()
	if err != nil || executable != request.Executable {
		return errors.Join(task.ErrIdentityMismatch, err)
	}
	if request.ExpectedOperation != "" {
		if _, err = pueue.ParseUpgradeOperationID(request.ExpectedOperation); err != nil {
			return err
		}
	}
	return nil
}

func (c invocation) executeGUIUpgrade(ctx context.Context, request gatewayservice.GUIUpgradeRequest, response Response) (Response, gatewayservice.GUIUpgradeResult, error) {
	c.arguments.GUIUpgradeRequest = ""
	c.guiChild, c.guiSource, c.expectedOperation = true, &request.SavedSource, request.ExpectedOperation
	c.noNewNativeOperation = request.NoNewNativeOperation
	c.diagnostic = io.Discard
	reply := response
	operationErr := c.validateGUIChildRequest(ctx, request)
	if operationErr == nil {
		reply, operationErr = c.upgrade(ctx, response)
	}
	if reply.Upgrade != nil {
		reply.Upgrade.RuntimePATHSource = request.PATHSource
	}
	code := 0
	if operationErr != nil {
		reply.Failure, reply.NextAction, code = publicError(operationErr)
	}
	reply.SourceConflict = gatewayservice.GUIUpgradeConflictDetail(operationErr)
	payload, encodeErr := json.Marshal(reply)
	operationErr = errors.Join(operationErr, encodeErr)
	result := gatewayservice.GUIUpgradeResult{Version: 1, Invocation: request.Invocation, ExitCode: code, Response: payload}
	if reply.Upgrade != nil {
		transition := reply.Upgrade.Supervisor
		result.OperationID, result.Phase, result.Pending = transition.OperationID, transition.Phase, transition.Pending
	}
	return reply, result, operationErr
}

func guiUpgradeRefusalPublicError(err error) (string, string, int, bool) {
	if nativeReadinessRequiredOnly(err) {
		return "gateway_native_readiness_required", "inspect_same_profile", 1, true
	}
	if reason, pure := gatewayservice.GUIUpgradeResumeRefusalReason(err); pure {
		switch reason {
		case gatewayservice.GUIUpgradeResumeAbsent:
			return "gateway_upgrade_resume_absent", "inspect_same_profile", 1, true
		case gatewayservice.GUIUpgradeResumeIncomplete:
			return "gateway_upgrade_resume_incomplete", "inspect_same_profile", 1, true
		case gatewayservice.GUIUpgradeResumeNotEligible:
			return "gateway_upgrade_resume_not_eligible", "inspect_same_profile", 1, true
		case gatewayservice.GUIUpgradeResumeUnsupported:
			return "gateway_upgrade_resume_unsupported", "inspect_same_profile", 1, true
		}
	}
	if kind, pure := gatewayservice.GUIUpgradeTargetFailureKind(err); pure {
		switch kind {
		case gatewayservice.GUIUpgradeTargetUnavailable:
			return "gateway_upgrade_target_unavailable", "inspect_same_profile", 1, true
		case gatewayservice.GUIUpgradeTargetChanged:
			return "gateway_upgrade_target_changed", "inspect_same_profile", 1, true
		}
	}
	return "", "", 0, false
}

func guiUpgradePublicError(err error) (string, string, int, bool) {
	if failure, next, code, matched := guiUpgradeRefusalPublicError(err); matched {
		return failure, next, code, true
	}

	var notStarted *gatewayservice.GUIUpgradeNotStartedError
	if errors.As(err, &notStarted) && notStarted.ExitCode > 0 && notStarted.ExitCode <= 255 && task.AllErrorCauses(err, func(cause error) bool {
		var observed *gatewayservice.GUIUpgradeNotStartedError
		return errors.As(cause, &observed) && observed.ExitCode > 0 && observed.ExitCode <= 255
	}) {
		return "gateway_upgrade_not_started", "retry_gateway_upgrade_same_profile", 3, true
	}
	if guiUpgradeUnknownOnly(err) {
		return "gateway_upgrade_uncertain", "inspect_same_profile", 3, true
	}
	if errors.Is(err, gatewayservice.ErrGUIUpgradeRecord) {
		return "gateway_upgrade_record_invalid", "stop_and_report", 1, true
	}
	return "", "", 0, false
}

func (c invocation) requestRetainedCurrentGUIUpgrade(ctx context.Context, local deviceclient.LocalContextInfo, response Response) (Response, error) {
	control := c.dependencies.GUIUpgradeResume
	if control == nil && runtime.GOOS != "darwin" {
		return response, gatewayservice.NewGUIUpgradeResumeRefusal(gatewayservice.GUIUpgradeResumeUnsupported)
	}
	if c.dependencies.NativeMaintenance == nil {
		return response, errors.New("original Native upgrade invocation authority is unavailable")
	}
	if err := c.guardGUIRoot(ctx, local.DelegateRoot, local.DelegateRootContext); err != nil {
		return response, err
	}
	if control == nil {
		manager, err := c.nativeServiceManager(local.DelegateExecutable)
		if err != nil {
			return response, err
		}
		control = manager
	}
	result, err := control.ResumeRetainedGUIUpgradeCurrent(ctx, gatewayservice.GUIUpgradeResumeCurrentRequest{Profile: c.profile, Root: local.DelegateRoot, ExpectedRoot: local.DelegateRootContext, SavedSource: guiUpgradeSource(local), Accepted: c.arguments.AcceptExecutionPolicyRemoval})
	_, reply, resultErr := c.finishGUIUpgradeResponse(result, response, err)
	return reply, resultErr
}
