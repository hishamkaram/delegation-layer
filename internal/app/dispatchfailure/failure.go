package dispatchfailure

import (
	"context"
	"errors"
	"fmt"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/teamfailure"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	providerrefusal "github.com/hishamkaram/delegation-layer/internal/provider/refusal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	supervisordiagnostic "github.com/hishamkaram/delegation-layer/internal/supervisor/diagnostic"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	continuationselection "github.com/hishamkaram/delegation-layer/internal/supervisor/selection/continuation"
	taskresourcepressure "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/resourcepressure"
	workspacedispatch "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/dispatch"
	workspacepending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/continuationfailure"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
)

func Classify(err error, taskRecord string) failureview.Failure {
	stage := "dispatch"
	var staged *admissionfailure.StageError
	if errors.As(err, &staged) {
		stage = staged.Stage()
	}
	if teamDispatchStage(stage) && !prooferr.DecisionIs(err, task.ErrRequestConflict) {
		failure := teamDispatchFailure(err)
		failure.Stage = stage
		return failure
	}

	code := dispatchFailureCode(err, stage, taskRecord)
	failure := failureview.Failure{
		Code:            code,
		Stage:           stage,
		NextAction:      dispatchFailureNextAction(code, taskRecord),
		RecoveryCommand: dispatchFailureRecoveryCommand(code, taskRecord),
	}
	if code == "retry_later" {
		failure.ReasonCode = runtimeRestartPendingReason
	}
	if code == "continuation_unavailable" {
		failure.ReasonCode = continuationFailureReason(err)
	}
	if supervisorFailureCode(code) {
		failure.ReasonCode = supervisordiagnostic.FailureReason(err)
		if taskRecord == "not_created" && failure.ReasonCode == "historical_target_not_ready" {
			failure.NextAction = "stop_and_report"
			failure.RecoveryCommand = ""
		}
	}
	if code == "invalid_request" {
		failure.ReasonCode = runnerRequestReason(err)
	}
	if pressure, ok := taskresourcepressure.ResourcePressureRefusal(err); ok {
		failure.ReasonCode = resourcePressureReason(pressure)
	}
	if code == "provider_unavailable" && providerrefusal.NativeCapabilityUnavailable(err) {
		failure.ReasonCode = providerCapabilityChangedReason
	}
	failure = adviseRetry(explainRefusal(failure, err), err, taskRecord)
	if stage == "inspect-provider" {
		failure.Inspection = inspectionFailureResponse(err)
	}
	return failure
}

// adviseRetry names the delay before a retry. A command that waited for another
// command's supervisor start may try again at once.
func adviseRetry(failure failureview.Failure, err error, taskRecord string) failureview.Failure {
	if failure.NextAction == "retry_later" {
		failure.RetryAfterSeconds = resourceRetryAfterSeconds
	}
	if taskRecord == "not_created" && startcontention.Only(err) {
		failure.NextAction = "retry_later"
	}
	return failure
}

// defaultInteractiveReason marks a request that only the provider's interactive
// default made unsupported. The caller corrects it with --interactive=false, so
// it needs neither another provider nor another permission.
const defaultInteractiveReason = "default_interactive_unsupported"

// explainRefusal adds the reason that the cause itself states, unless the code
// already has one.
func explainRefusal(failure failureview.Failure, err error) failureview.Failure {
	var refused *interactionmode.DefaultRefusedError
	unsupported := failure.Code == "unsupported_option" || failure.Code == "unsupported_cwd_encoding" || failure.Code == "unsupported_brief_encoding"
	if unsupported && errors.As(err, &refused) && prooferr.Explains(refused, err) {
		failure.ReasonCode, failure.NextAction = defaultInteractiveReason, "correct_request"
	}
	if failure.ReasonCode == "" {
		failure.ReasonCode, _ = explainCause(err)
	}
	return failure
}

func continuationFailureReason(err error) string {
	reason := continuationfailure.ReasonOf(err)
	switch reason {
	case continuationfailure.PredecessorRecordsUnavailable,
		continuationfailure.PredecessorEnvironmentUnrecorded,
		continuationfailure.ProfilesUnavailable,
		continuationfailure.PredecessorSessionUnavailable,
		continuationfailure.ValidationFailed,
		continuationfailure.PredecessorObservationFailed,
		continuationfailure.PredecessorReconciliationFailed,
		continuationfailure.PredecessorSubmissionUnavailable,
		continuationfailure.PredecessorRunnerLeaseObservationFailed,
		continuationfailure.PredecessorRunnerLeaseBusy,
		continuationfailure.PredecessorOutcomeUnavailable,
		continuationfailure.PredecessorSessionHandoffFailed:
		return string(reason)
	default:
		return ""
	}
}

// providerCapabilityChangedReason marks an unavailable provider whose whole
// refusal is a capability the recorded launch requires and the installed CLI
// no longer offers. Its public detail is fixed and names no provider value.
const providerCapabilityChangedReason = "provider_capability_changed"

const defaultInteractiveDetail = "This provider starts interactive tasks by default, but this request cannot be interactive. Pass --interactive=false to start an ordinary task."

const runtimeRestartPendingReason = "runtime_restart_pending"

const providerCapabilityChangedDetail = "The installed provider CLI no longer offers a capability that this task's recorded launch requires."

// Reason codes for a request whose --runner contradicts the runner ownership
// its command needs. Each marks a whole refusal by one exact owned leaf.
const (
	managedWorkspaceRunnerReason = "managed_workspace_runner_conflict"
	continuationRunnerReason     = "continuation_runner_conflict"
)

// runnerRequestReason reports the reason code of an error whose every leaf is
// one exact runner-request refusal, or "" for any other error. A joined
// storage, evidence, identity, or close fault fails the whole predicate.
func runnerRequestReason(err error) string {
	switch {
	case prooferr.AllErrorCauses(err, workspacedispatch.IsManagedRunnerRequest):
		return managedWorkspaceRunnerReason
	case prooferr.AllErrorCauses(err, continuationselection.IsContinuationRunnerRequest):
		return continuationRunnerReason
	default:
		return ""
	}
}

// runnerRequestDetail is the fixed correction guidance for a runner-request
// reason code, or "" for any other reason.
func runnerRequestDetail(reason string) string {
	switch reason {
	case managedWorkspaceRunnerReason:
		return "A managed workspace uses Delegate's automatic runner; omit --runner."
	case continuationRunnerReason:
		return "An explicit continuation runner must match the predecessor's recorded runner; omit --runner to select the runner automatically."
	default:
		return ""
	}
}

// supervisorFailureCode reports the failure codes whose reason codes come
// from supervisordiagnostic.FailureReason and whose detail is supervisor-specific.
func supervisorFailureCode(code string) bool {
	return code == "supervisor_owner_incompatible" || code == "supervisor_upgrade_required" || code == "supervisor_migration_blocked" || code == "supervisor_setup_failed"
}

func inspectionFailureResponse(err error) *failureview.Inspection {
	response := &failureview.Inspection{
		Class: inspectionFailureClass(err), DeadlineState: "unknown",
	}
	var contextual *admissionfailure.InspectionFailureContextError
	if errors.As(err, &contextual) {
		response.DeadlineState = contextual.DeadlineState()
		response.JournalTaskID = contextual.TaskID()
	}
	return response
}

func inspectionFailureClass(err error) string {
	switch {
	case errors.Is(err, prooferr.ErrUncertainDurability):
		// A failed durability proof says nothing about the evidence, even
		// when a reader also reported it invalid or the deadline also passed;
		// a retry repeats the proof.
		return "inspection_durability_uncertain"
	case prooferr.DecisionIs(err, inspectioncontract.ErrAdmissionExpired):
		return "admission_deadline_expired"
	case errors.Is(err, admissionfailure.ErrInspectionWorkerUnavailable):
		return "inspection_worker_failed"
	case errors.Is(err, providercontract.ErrProfileUnavailable):
		return "provider_unavailable"
	case prooferr.DecisionIs(err, task.ErrEvidenceFault), prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch):
		return "inspection_evidence_invalid"
	case errors.Is(err, task.ErrLockBusy):
		return "inspection_journal_contended"
	case errors.Is(err, commandstatus.ErrStatusOperational), errors.Is(err, queueprotocol.ErrControlLimit),
		errors.Is(err, queueprotocol.ErrUnknown), errors.Is(err, queueprotocol.ErrInFlight):
		return "supervisor_observation_failed"
	case errors.Is(err, context.DeadlineExceeded):
		return "observation_deadline_exceeded"
	case errors.Is(err, context.Canceled):
		return "observation_canceled"
	default:
		return "inspection_failed"
	}
}

func dispatchFailureCode(err error, stage, taskRecord string) string {
	if _, ok := taskresourcepressure.ResourcePressureRefusal(err); ok {
		return "resource_pressure"
	}
	if code := dispatchSubmissionFailureCode(err, stage, taskRecord); code != "" {
		return code
	}
	if code := prunedFailureCode(err, stage); code != "" {
		return code
	}
	if code := dispatchCauseFailureCode(err); code != "" {
		return code
	}
	if code := dispatchFailureStageCode(stage); code != "" {
		return code
	}
	if taskRecord == "created" {
		return "task_operation_failed"
	}
	return "dispatch_failed"
}

func dispatchSubmissionFailureCode(err error, stage, taskRecord string) string {
	if taskRecord != "created" {
		return ""
	}
	switch {
	case stage == "submit-task" && errors.Is(err, pueue.ErrSubmissionUncertain):
		return "task_submission_uncertain"
	case stage == "enqueue-task" && errors.Is(err, pueue.ErrEnqueueUncertain):
		return "task_launch_uncertain"
	default:
		return ""
	}
}

// requestRefused reports that an operand the caller passed explains the error,
// at whichever stage that showed.
func requestRefused(err error) bool {
	operand, _ := explainOperand(err)
	return operand != "" || runnerRequestReason(err) != ""
}

// dispatchCauseFailureCode names the refusal its cause establishes. A cause
// joined to a failed proof establishes none: prooferr.DecisionIs leaves it to the
// stage code, as the inspection class does.
func dispatchCauseFailureCode(err error) string {
	if code := privateRuntimeFailureCode(err); code != "" {
		return code
	}
	if requestRefused(err) {
		return "invalid_request"
	}
	if code := workspaceFailureCode(err); code != "" {
		return code
	}
	if code := providerRequestFailureCode(err); code != "" {
		return code
	}
	switch {
	case prooferr.DecisionIs(err, infraprotocol.ErrOwnerIncompatible):
		return "supervisor_owner_incompatible"
	case prooferr.DecisionIs(err, providerpermission.ErrUnsupportedOption):
		return "unsupported_option"
	case prooferr.DecisionIs(err, task.ErrRequestConflict):
		return "task_request_conflict"
	case prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch):
		return "task_identity_mismatch"
	case prooferr.DecisionIs(err, pueue.ErrPrivateSupervisorMigrationBusy):
		return "supervisor_migration_blocked"
	case prooferr.DecisionIs(err, queueprotocol.ErrPrivateSupervisorMigrationRequired):
		return "supervisor_upgrade_required"
	case prooferr.DecisionIs(err, grouprecord.ErrGroupMigrationBusy):
		return "supervisor_migration_blocked"
	case prooferr.DecisionIs(err, grouprecord.ErrGroupMigrationUnsupported):
		return "supervisor_migration_unsupported"
	case prooferr.DecisionIs(err, grouprecord.ErrGroupMigrationRequired):
		return "supervisor_upgrade_required"
	case prooferr.DecisionIs(err, providercontract.ErrProfileUnavailable):
		return "provider_unavailable"
	default:
		return ""
	}
}

func privateRuntimeFailureCode(err error) string {
	if startcontention.Only(err) {
		return "supervisor_setup_failed"
	}
	if prooferr.DecisionIs(err, restartstate.ErrPrivateRuntimeRestartPending) {
		if prooferr.AllErrorCauses(err, func(cause error) bool {
			return errors.Is(cause, restartstate.ErrPrivateRuntimeRestartPending)
		}) {
			return "retry_later"
		}
		return "supervisor_setup_failed"
	}
	return ""
}

func providerRequestFailureCode(err error) string {
	switch {
	case prooferr.DecisionIs(err, providerpermission.ErrUnsupportedPermission):
		return "unsupported_permission"
	case prooferr.DecisionIs(err, providerpermission.ErrUnsupportedCwdEncoding):
		return "unsupported_cwd_encoding"
	case prooferr.DecisionIs(err, providerpermission.ErrUnsupportedBriefEncoding):
		return "unsupported_brief_encoding"
	default:
		return ""
	}
}

func workspaceFailureCode(err error) string {
	switch {
	case prooferr.DecisionIs(err, workspace.ErrReleased):
		return "workspace_released"
	case workspacepending.PendingError(err):
		return "workspace_busy"
	case prooferr.DecisionIs(err, workspace.ErrIdentity), prooferr.DecisionIs(err, gitrepocontract.ErrIdentityMismatch):
		return "workspace_identity_changed"
	default:
		return ""
	}
}

// prunedFailureCode reports a retired task ID. Only a pure ErrTaskPruned
// qualifies: a joined fault keeps that fault's classification. A retired
// predecessor refuses continuation; a retired explicit ID refuses admission.
func prunedFailureCode(err error, stage string) string {
	if !taskretirement.PrunedOnly(err) {
		return ""
	}
	switch stage {
	case "resolve-predecessor", "load-predecessor", "load-continuation-session", "validate-continuation", "resolve-continuation-supervisor":
		return "predecessor_pruned"
	default:
		return "task_pruned"
	}
}

func dispatchFailureStageCode(stage string) string {
	switch stage {
	case "validate-request":
		return "invalid_request"
	case "prepare-provider", "finalize-provider", "select-provider", "validate-profile", "record-runtime-capability":
		return "provider_preparation_failed"
	case "prepare-supervisor-executables", "prepare-supervisor-options", "start-supervisor":
		return "supervisor_setup_failed"
	case "inspect-provider":
		return "provider_preflight_failed"
	case "prepare-task-submission":
		return "task_submission_preparation_failed"
	case "resolve-runner":
		return "delegate_installation_incomplete"
	case "resolve-state-root":
		return "state_root_unavailable"
	case "prepare-workspace":
		return "workspace_preparation_failed"
	case "resolve-predecessor", "load-predecessor", "load-continuation-session", "validate-continuation", "resolve-continuation-supervisor":
		return "continuation_unavailable"
	case "resolve-continuation-provider":
		return "provider_unavailable"
	case "check-continuation-capability":
		return "unsupported_continuation"
	default:
		return ""
	}
}

func dispatchFailureNextAction(code, taskRecord string) string {
	switch code {
	case "unsupported_permission":
		return "choose_supported_permission"
	case "unsupported_cwd_encoding":
		return "choose_provider_with_byte_cwd_support"
	case "unsupported_brief_encoding":
		return "correct_request"
	case "supervisor_owner_incompatible":
		return "stop_and_report"
	}
	switch taskRecord {
	case "created":
		return "check_status"
	case "not_created":
		return notCreatedFailureNextAction(code)
	}
	return "stop_and_report"
}

// notCreatedFailureNextAction is the next action for a failure that created
// no task record.
func notCreatedFailureNextAction(code string) string {
	switch code {
	case "resource_pressure", "retry_later":
		return "retry_later"
	case "supervisor_upgrade_required":
		return "run_supervisor_migrate"
	case "supervisor_migration_blocked":
		return "wait_for_legacy_work"
	case "invalid_request", "unsupported_option", "task_pruned", "predecessor_pruned":
		return "correct_request"
	}
	return "stop_and_report"
}

func dispatchFailureRecoveryCommand(code, taskRecord string) string {
	if code != "supervisor_upgrade_required" || taskRecord != "not_created" {
		return ""
	}
	return "delegate supervisor migrate --root <same-state-root> --json"
}

// PublicError is the detailed public error for a failure whose code
// has a typed detail, or nil when the command error is presented unchanged.
func PublicError(failure failureview.Failure, err error) error {
	if reason, message := explainCause(err); reason != "" && reason == failure.ReasonCode {
		return failureview.Fixed(message, err)
	}
	switch {
	// Mixed causes remain operational faults, but their private supervisor
	// diagnostics require the same public presentation as a pure pending refusal.
	case prooferr.DecisionIs(err, restartstate.ErrPrivateRuntimeRestartPending):
		return supervisorfailure.Public(failureview.Message(failure.Code), err)
	case failure.Code == "resource_pressure":
		return publicResourceError(failureview.Message(failure.Code), err)
	case supervisorFailureCode(failure.Code) && failure.ReasonCode != "":
		return publicSupervisorRefusal(failure, err)
	case failure.Code == "supervisor_setup_failed" && failure.Stage == "start-supervisor" && failure.NextAction == "stop_and_report":
		return failureview.Fixed(failureview.Message(failure.Code)+" Check delegate supervisor status --json with the same root. If an upgrade is pending, keep its operation ID. Check the original task ID before resubmitting.", err)
	case failure.Code == "invalid_request" && runnerRequestDetail(failure.ReasonCode) != "":
		return failureview.Fixed(failureview.Message(failure.Code)+" "+runnerRequestDetail(failure.ReasonCode), err)
	case failure.ReasonCode == defaultInteractiveReason:
		return failureview.Fixed(defaultInteractiveDetail, err)
	case failure.Code == "unsupported_brief_encoding":
		return failureview.Fixed(failureview.Message(failure.Code), err)
	case failure.ReasonCode == providerCapabilityChangedReason:
		return failureview.Fixed(failureview.Message(failure.Code)+" "+providerCapabilityChangedDetail, err)
	default:
		return nil
	}
}

// publicSupervisorRefusal states the supervisor's own reason. An explicit task ID
// can exist already, so a start in progress then advises a check, not a retry.
func publicSupervisorRefusal(failure failureview.Failure, err error) error {
	message := failureview.Message(failure.Code)
	if startcontention.Only(err) && failure.NextAction != "retry_later" {
		return supervisorfailure.Fixed(message+" "+supervisorfailure.StartInProgress+" Check the original task ID before resubmitting.", err)
	}
	return supervisorfailure.Public(message, err)
}

// resourceRetryAfterSeconds is the advisory delay for retry_later guidance.
const resourceRetryAfterSeconds = 30

// resourcePressureReason names the refused metric and how it was confirmed.
func resourcePressureReason(pressure resourceadmission.Pressure) string {
	return string(pressure.Metric) + "_" + string(pressure.Basis)
}

// resourcePublicError presents a resource refusal with its metric and basis
// while keeping the complete command error as its cause.
type resourcePublicError struct {
	message string
	cause   error
}

func (e *resourcePublicError) Error() string { return e.message }

func (e *resourcePublicError) Unwrap() error { return e.cause }

func publicResourceError(message string, err error) error {
	if pressure, ok := taskresourcepressure.ResourcePressureRefusal(err); ok {
		message += fmt.Sprintf(" Pressure: %s (%s).", pressure.Metric, pressure.Basis)
	}
	return &resourcePublicError{message: message, cause: err}
}

func TeamExitCode(err error) (int, bool) {
	var staged *admissionfailure.StageError
	if !errors.As(err, &staged) || !teamDispatchStage(staged.Stage()) {
		return 0, false
	}
	return teamfailure.ExitCode(err), true
}

func teamDispatchStage(stage string) bool {
	return stage == "resolve-team-member" || stage == "validate-team-project"
}

func teamDispatchFailure(err error) failureview.Failure {
	failure := teamfailure.Describe(err)
	code := "team_selection_invalid"
	if teamfailure.ExitCode(err) == 1 {
		code = "team_catalog_unavailable"
	}
	return failureview.Failure{Code: code, ReasonCode: failure.Code, NextAction: failure.NextAction}
}
