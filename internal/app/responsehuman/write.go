package responsehuman

import (
	"fmt"
	"io"
	"strings"

	sessionhuman "github.com/hishamkaram/delegation-layer/internal/app/runtimesession/human"

	"github.com/hishamkaram/delegation-layer/internal/app/activityview"
	"github.com/hishamkaram/delegation-layer/internal/app/alertview"
	"github.com/hishamkaram/delegation-layer/internal/app/artifactview"
	"github.com/hishamkaram/delegation-layer/internal/app/checkpointview"
	"github.com/hishamkaram/delegation-layer/internal/app/hostview"
	"github.com/hishamkaram/delegation-layer/internal/app/interactionview"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	"github.com/hishamkaram/delegation-layer/internal/app/ownerstop"
	"github.com/hishamkaram/delegation-layer/internal/app/prune"
	"github.com/hishamkaram/delegation-layer/internal/app/resourceview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"
	"github.com/hishamkaram/delegation-layer/internal/app/settlementview"
	"github.com/hishamkaram/delegation-layer/internal/app/successorview"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorguidance"
	"github.com/hishamkaram/delegation-layer/internal/app/taskview"
	waithuman "github.com/hishamkaram/delegation-layer/internal/app/taskwait/human"
	"github.com/hishamkaram/delegation-layer/internal/app/workspaceview"

	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
)

func Write(w io.Writer, response controlresponse.Envelope) error {
	var output strings.Builder
	if response.Command != "schedule" {
		writeHumanSummary(&output, response)
	}
	activityview.WriteHuman(&output, response.Activity)
	alertview.WriteSummary(&output, response.Alerts)
	alertview.WriteSetting(&output, response.AlertSetting)
	if saved := response.Saved; saved != nil {
		fmt.Fprintf(&output, "saved path=%q length=%d sha256=%s\n", saved.Path, saved.Length, saved.SHA256)
	}
	waithuman.WriteHuman(&output, response.Wait)
	prune.WriteHuman(&output, response.TaskPrune)
	writeHumanMaintenanceFacts(&output, response.ControlFact, response.Settlement)
	if settled := response.Settlement; settled != nil {
		fmt.Fprintf(&output, "settlement administrative_state=%s native_execution=%s permission=%s challenge=%s confirmed_at=%s held_claims=%s\n", settled.AdministrativeState, settled.NativeExecution, settled.Permission, settled.Challenge, settled.ConfirmedAt, strings.Join(settled.HeldClaims, ","))
	}
	scheduleview.WriteReliability(&output, response.SchedulePolicy, response.ScheduleHealth)
	if response.LastProviderOutputAt != "" {
		fmt.Fprintf(&output, "last_provider_output_at=%s source=capture_metadata\n", response.LastProviderOutputAt)
	}
	resourceview.WriteHuman(&output, response.ResourceAdmission)
	if selected := response.Team; selected != nil {
		fmt.Fprintf(&output, "team scope=%s id=%s member=%s revision=%d\n", selected.Target.Team.Scope, selected.Target.Team.TeamID, selected.Target.MemberID, selected.TeamRevision)
	}
	writeHumanSupervisor(&output, response.SupervisorControl)
	sessionhuman.WriteHuman(&output, response.RuntimeSession)
	ownerstop.WriteHuman(&output, response.SupervisorOwner)
	writeHumanContinuation(&output, response.Continuation)
	successorview.WriteHuman(&output, response.ContinuedBy)
	artifactview.Payload(&output, response.Payload)
	writeHumanOutputDiagnostics(&output, response.Diagnostics)
	sessionhuman.WriteRecoveryGuidance(&output, response.Failure)
	writeHumanRecheck(&output, response.Recheck)
	artifactview.Raw(&output, response.Raw)
	writeHumanStops(&output, response.Stop, response.Stops)
	workspaceview.WriteHuman(&output, response.Workspace, response.Workspaces, response.WorkspaceCursor)
	checkpointview.WriteHuman(&output, response.Checkpoint, response.Checkpoints, response.CheckpointCursor)
	hostview.WriteHuman(&output, response.Scheduler)
	scheduleview.WriteHistory(&output, response.ScheduleHistory)
	scheduleview.WriteExecution(&output, response.ScheduleExecution)
	if err := scheduleview.WriteHuman(&output, response.Schedule, response.Schedules, response.ScheduleCursor, response.ScheduleWarnings); err != nil {
		return err
	}
	if err := interactionview.WriteHuman(&output, response.InteractionProvider, response.Interaction, response.Delivery, response.Events, response.Cursor); err != nil {
		return err
	}
	if response.Command == "schedule" && response.Schedule != nil && response.Schedule.Request != nil && output.Len() > 2<<20 {
		return commandoutput.ErrJSONResponseTooLarge
	}
	if (response.ScheduleHistory != nil || response.ScheduleExecution != nil) && output.Len() > commandoutput.MaxJSONResponseBytes {
		return commandoutput.ErrJSONResponseTooLarge
	}
	return commandoutput.WriteAll(w, []byte(output.String()))
}

func writeHumanSummary(output *strings.Builder, response controlresponse.Envelope) {
	fmt.Fprintf(output, "command=%s root_id=%s task_id=%s admission=%s liveness=%s publication=%s", response.Command, response.RootID, response.TaskID, response.Admission, response.Liveness, response.Publication)
	if response.Status != "" {
		fmt.Fprintf(output, " status=%s", response.Status)
	}
	if response.InteractionMode != "" {
		fmt.Fprintf(output, " interaction_mode=%s", response.InteractionMode)
	}
	output.WriteByte('\n')
	if response.Status == taskview.CancelledBeforeLaunch && response.Error == "" {
		fmt.Fprintln(output, taskview.CancellationMessage)
	}
}

func writeHumanSupervisor(output *strings.Builder, control *controlresponse.SupervisorControl) {
	if control == nil {
		return
	}
	fmt.Fprintf(output, "supervisor action=%s state=%s legacy_reachability=%s active_work=%s next_action=%s", control.Action, control.State, control.LegacyReachability, control.ActiveWork, control.NextAction)
	if control.ReasonCode != "" {
		fmt.Fprintf(output, " reason_code=%s", control.ReasonCode)
	}
	if control.MigrationReadiness != "" {
		fmt.Fprintf(output, " migration_readiness=%s", control.MigrationReadiness)
	}
	if control.ObservedAt != "" {
		fmt.Fprintf(output, " observed_at=%s", control.ObservedAt)
	}
	if control.DiagnosticSnapshotAt != "" {
		fmt.Fprintf(output, " diagnostic_snapshot_at=%s", control.DiagnosticSnapshotAt)
	}
	if control.MigrationPhase != "" {
		fmt.Fprintf(output, " migration_phase=%s", control.MigrationPhase)
	}
	output.WriteByte('\n')
	for _, failure := range control.ClientFailures {
		fmt.Fprintln(output, supervisorguidance.ClientFact(failure))
	}
	if control.Guidance != "" {
		fmt.Fprintln(output, control.Guidance)
	}
	if binding := control.InstallationBinding; binding != nil {
		fmt.Fprintf(output, "installation_binding scope=%s verification=%s relation=%s client_selected=%s client_recorded=%s daemon_selected=%s daemon_recorded=%s\n", binding.Scope, binding.Verification, binding.Relation, binding.Client.SelectedAvailability, binding.Client.RecordedAvailability, binding.Daemon.SelectedAvailability, binding.Daemon.RecordedAvailability)
	}
	if blocker := control.FirstBlocker; blocker != nil {
		fmt.Fprintf(output, "first_blocker kind=%s task_id=%s operation_id=%s", blocker.Kind, blocker.TaskID, blocker.OperationID)
		if blocker.Entry != "" {
			output.WriteString(` entry="` + blocker.Entry + `"`)
		}
		fmt.Fprintf(output, " queue_state=%s reason_code=%s next_action=%s\n", blocker.QueueState, blocker.ReasonCode, blocker.NextAction)
	}
	if upgrade := control.Upgrade; upgrade != nil {
		fmt.Fprintf(output, "upgrade operation_id=%s mode=%s phase=%s completed=%t\n", upgrade.OperationID, upgrade.Mode, upgrade.Phase, upgrade.Completed)
		if len(upgrade.CompletionCommand) > 0 {
			fmt.Fprintf(output, "completion_command=%q\n", upgrade.CompletionCommand)
		}
	}
	writeSupervisorRestart(output, control)
}

func writeSupervisorRestart(output *strings.Builder, control *controlresponse.SupervisorControl) {
	if restart := control.RuntimeRestart; restart != nil {
		fmt.Fprintf(output, "runtime_restart from_startup=%s", restart.FromStartup)
		if restart.Phase != "" {
			fmt.Fprintf(output, " phase=%s", restart.Phase)
		}
		if restart.SuccessorStartup != "" {
			fmt.Fprintf(output, " successor_startup=%s", restart.SuccessorStartup)
		}
		if restart.Custody != "" {
			fmt.Fprintf(output, " custody=%s observed_at=%s", restart.Custody, restart.ObservedAt)
		}
		if restart.OperationPending {
			output.WriteString(" operation_pending=true")
		}
		output.WriteByte('\n')
	}
}

func writeHumanContinuation(output *strings.Builder, continuation *controlresponse.Continuation) {
	if continuation == nil {
		return
	}
	fmt.Fprintf(output, "continuation resumable=%t mode=%s", continuation.Resumable, continuation.Mode)
	if continuation.PredecessorID != "" {
		fmt.Fprintf(output, " predecessor_task_id=%s", continuation.PredecessorID)
	}
	if continuation.SessionSource != "" {
		fmt.Fprintf(output, " session_source=%s", continuation.SessionSource)
	}
	if continuation.ContinueCommand != "" {
		fmt.Fprintf(output, " command=%s", continuation.ContinueCommand)
	}
	output.WriteByte('\n')
}

func writeHumanRecheck(output *strings.Builder, recheck *controlresponse.Recheck) {
	if recheck == nil {
		return
	}
	fmt.Fprintf(output, "recheck status=%s assessment_id=%s report=%s", recheck.Status, recheck.AssessmentID, recheck.ReportPath)
	if recheck.AnswerPath != "" {
		fmt.Fprintf(output, " answer=%s", recheck.AnswerPath)
	}
	output.WriteByte('\n')
}

func writeHumanStops(output *strings.Builder, stop *controlresponse.Stop, stops []controlresponse.Stop) {
	if stop != nil {
		writeHumanStop(output, "stop", *stop)
	}
	for _, item := range stops {
		writeHumanStop(output, "stop", item)
	}
}

func writeHumanOutputDiagnostics(output *strings.Builder, diagnostics []outputdiagnostic.OutputDiagnostic) {
	for _, diagnostic := range diagnostics {
		fmt.Fprintf(output, "diagnostic code=%s message=%s", diagnostic.Code, diagnostic.Message)
		if diagnostic.Field != "" {
			fmt.Fprintf(output, " field=%s", diagnostic.Field)
		}
		if diagnostic.Event != 0 {
			fmt.Fprintf(output, " event=%d", diagnostic.Event)
		}
		if diagnostic.Offset != 0 {
			fmt.Fprintf(output, " offset=%d", diagnostic.Offset)
		}
		output.WriteByte('\n')
	}
}

func writeHumanStop(output *strings.Builder, prefix string, stop controlresponse.Stop) {
	fmt.Fprintf(output, "%s request_id=%s requested=%t matched=%t attempted=%t in_flight=%t observed_state=%s terminated=%t", prefix, stop.RequestID, stop.Requested, stop.Matched, stop.Attempted, stop.InFlight, stop.ObservedState, stop.Terminated)
	if stop.Action != "" {
		fmt.Fprintf(output, " action=%s", stop.Action)
	}
	if stop.NumericTaskID != nil {
		fmt.Fprintf(output, " numeric_task_id=%d", *stop.NumericTaskID)
	}
	if stop.Acknowledged != nil {
		fmt.Fprintf(output, " acknowledged=%t", *stop.Acknowledged)
	}
	output.WriteByte('\n')
}

func writeHumanMaintenanceFacts(output *strings.Builder, controlFact *controlresponse.ControlFact, settlement *settlementview.Response) {
	if fact := controlFact; fact != nil {
		fmt.Fprintf(output, "control_fact kind=%s id=%s fact=%s name=%q reason_code=%s next_action=%s\n", fact.ResourceKind, fact.ResourceID, fact.FactKind, fact.Name, fact.ReasonCode, fact.NextAction)
	}
	if settled := settlement; settled != nil && settled.TargetKind != "" {
		fmt.Fprintf(output, "settlement_target kind=%s operation_id=%s acknowledged_missing_facts=%s\n", settled.TargetKind, settled.OperationID, strings.Join(settled.AcknowledgedMissingFacts, ","))
	}
}
