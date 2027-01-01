package response

import (
	"errors"

	alertsetting "github.com/hishamkaram/delegation-layer/internal/alerts/setting"
	alertsummary "github.com/hishamkaram/delegation-layer/internal/alerts/summary"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/app/capability"
	"github.com/hishamkaram/delegation-layer/internal/app/checkpointview"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"
	"github.com/hishamkaram/delegation-layer/internal/app/hostview"
	"github.com/hishamkaram/delegation-layer/internal/app/nativeread"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	"github.com/hishamkaram/delegation-layer/internal/app/ownerstop"
	"github.com/hishamkaram/delegation-layer/internal/app/prune"
	"github.com/hishamkaram/delegation-layer/internal/app/resourceview"
	"github.com/hishamkaram/delegation-layer/internal/app/runtimerestart"
	"github.com/hishamkaram/delegation-layer/internal/app/runtimesession"
	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorupgrade"
	"github.com/hishamkaram/delegation-layer/internal/app/workspaceview"
	installedbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/binding"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logdescriptor"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/outputactivity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
	taskcurrentview "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentview"
	taskqueueview "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueview"
	checkpointdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description/checkpoint"

	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"

	"github.com/hishamkaram/delegation-layer/internal/app/settlementview"
	"github.com/hishamkaram/delegation-layer/internal/app/successorview"
	"github.com/hishamkaram/delegation-layer/internal/app/taskwait"

	"github.com/hishamkaram/delegation-layer/internal/app/assurance"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"

	"github.com/hishamkaram/delegation-layer/internal/resultread"
	schedulehealth "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/health"
	schedulequota "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/quota"
	"github.com/hishamkaram/delegation-layer/internal/taskread"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
)

type ControlFact struct {
	ResourceKind string `json:"resource_kind"`
	ResourceID   string `json:"resource_id,omitempty"`
	FactKind     string `json:"fact_kind"`
	Name         string `json:"name"`
	ReasonCode   string `json:"reason_code"`
	NextAction   string `json:"next_action"`
}

// Envelope is the bounded public control response. Payload and sealed raw
// output are described by immutable digests; live raw descriptors carry only
// rooted paths and availability. ResultRange contains only a bounded page after
// verification of the complete committed payload.
type Envelope struct {
	TaskObservation        *taskcurrentview.CurrentTaskObservation `json:"task_observation,omitempty"`
	TaskRead               *taskread.Response                      `json:"task_read,omitempty"`
	NativeRead             *nativeread.Response                    `json:"native_read,omitempty"`
	Saved                  *resultread.Saved                       `json:"saved,omitempty"`
	ControlFact            *ControlFact                            `json:"control_fact,omitempty"`
	ResultRange            *resultread.Range                       `json:"result_range,omitempty"`
	Settlement             *settlementview.Response                `json:"settlement,omitempty"`
	TaskPrune              *prune.Response                         `json:"prune,omitempty"`
	ExecutionAssurance     *assurance.Observation                  `json:"execution_assurance,omitempty"`
	Connector              *connectorview.Response                 `json:"connector,omitempty"`
	LastProviderOutputAt   string                                  `json:"last_provider_output_at,omitempty"`
	ProviderOutputActivity *outputactivity.OutputActivity          `json:"provider_output_activity,omitempty"`
	Wait                   *taskwait.Report                        `json:"wait,omitempty"`
	ScheduleHealth         *schedulehealth.Health                  `json:"schedule_health,omitempty"`
	SchedulePolicy         *schedulequota.QuotaPolicy              `json:"schedule_policy,omitempty"`
	Interaction            *taskinteraction.InteractionState       `json:"interaction,omitempty"`
	// InteractionProvider names who asks, for human output of a local task.
	InteractionProvider string                               `json:"-"`
	Delivery            *taskinteraction.InteractionDelivery `json:"delivery,omitempty"`
	Events              []taskinteraction.InteractionEvent   `json:"events,omitempty"`
	Cursor              *uint64                              `json:"cursor,omitempty"`
	SchemaVersion       int                                  `json:"schema_version"`
	Command             string                               `json:"command"`
	RootID              string                               `json:"root_id,omitempty"`
	TaskID              string                               `json:"task_id,omitempty"`
	TaskRecord          string                               `json:"task_record,omitempty"`
	// InteractionMode is the mode a dispatch, continue or preflight settled, or
	// the saved mode of the task a retry found. It is absent before that.
	InteractionMode interactionmode.Mode  `json:"interaction_mode,omitempty"`
	Team            *taskteam.TeamContext `json:"team,omitempty"`
	ParentTaskID    string                `json:"parent_task_id,omitempty"`
	Status          string                `json:"status,omitempty"`
	// Activity is what the task is doing now. Locally status reports it, and
	// collect while it waits; a remote device says it in every answer about a task.
	Activity *activity.State `json:"activity,omitempty"`
	// Alerts is what became of the task's question alerts. Only status reports it.
	Alerts *alertsummary.View `json:"alerts,omitempty"`
	// AlertSetting is the saved choice. Only the alerts command reports it.
	AlertSetting *alertsetting.Setting `json:"alert_setting,omitempty"`
	// History is "pruned" only for a task whose history retention retired.
	History           string                               `json:"history,omitempty"`
	Retirement        *Retirement                          `json:"retirement,omitempty"`
	Admission         string                               `json:"admission"`
	Liveness          string                               `json:"liveness"`
	Publication       string                               `json:"publication"`
	Outcome           *taskoutcome.OutcomeRecord           `json:"outcome,omitempty"`
	Payload           *taskpayload.PayloadDescriptor       `json:"payload,omitempty"`
	Raw               []logdescriptor.LogDescriptor        `json:"raw,omitempty"`
	EvidenceSHA256    string                               `json:"evidence_sha256,omitempty"`
	Supervisor        *taskqueueview.SupervisorObservation `json:"supervisor,omitempty"`
	SupervisorControl *SupervisorControl                   `json:"supervisor_control,omitempty"`
	SupervisorOwner   *ownerstop.Response                  `json:"supervisor_owner,omitempty"`
	Stops             []Stop                               `json:"stops,omitempty"`
	Stop              *Stop                                `json:"stop,omitempty"`
	Pending           *Pending                             `json:"pending,omitempty"`
	Capability        *capability.Report                   `json:"capability,omitempty"`
	Continuation      *Continuation                        `json:"continuation,omitempty"`
	ContinuedBy       *successorview.Response              `json:"continued_by,omitempty"`
	Failure           *failureview.Failure                 `json:"failure,omitempty"`
	ResourceAdmission *resourceview.Response               `json:"resource_admission,omitempty"`
	RuntimeSession    *runtimesession.Response             `json:"runtime_session,omitempty"`
	Diagnostics       []outputdiagnostic.OutputDiagnostic  `json:"diagnostics,omitempty"`
	Recheck           *Recheck                             `json:"recheck,omitempty"`
	Error             string                               `json:"error,omitempty"`
	ErrorTruncated    bool                                 `json:"error_truncated,omitempty"`
	Workspace         *workspacedescription.Description    `json:"workspace,omitempty"`
	Workspaces        []workspacedescription.Description   `json:"workspaces,omitempty"`
	WorkspaceCursor   string                               `json:"workspace_cursor,omitempty"`
	WorkspaceSupport  *workspaceview.Support               `json:"workspace_support,omitempty"`
	Checkpoint        *checkpointview.Response             `json:"checkpoint,omitempty"`
	// Checkpoints is set only by a successful list. The pointer keeps an
	// empty page as [] there while every other command omits the field.
	Checkpoints        *[]checkpointdescription.CheckpointDescription `json:"checkpoints,omitempty"`
	CheckpointCursor   string                                         `json:"checkpoint_cursor,omitempty"`
	Schedule           *scheduleview.Response                         `json:"schedule,omitempty"`
	Schedules          *[]scheduleview.ListRow                        `json:"schedules,omitempty"`
	ScheduleCursor     string                                         `json:"schedule_cursor,omitempty"`
	ScheduleWarnings   []scheduleview.Warning                         `json:"schedule_warnings,omitempty"`
	ScheduleHistory    *scheduleview.HistoryResponse                  `json:"schedule_history,omitempty"`
	ScheduleExecution  *scheduleview.ExecutionResponse                `json:"schedule_execution,omitempty"`
	ScheduleQueryError *scheduleview.QueryErrorResponse               `json:"schedule_query_error,omitempty"`
	Scheduler          *hostview.Response                             `json:"scheduler,omitempty"`
}

// Retirement is the archival synopsis kept by a task's retirement
// record. It is not an outcome or liveness observation: those records were
// removed with the task.
type Retirement struct {
	ClosureKind string `json:"closure_kind"`
	Publication string `json:"publication"`
	ClosedAt    string `json:"closed_at"`
	RetiredAt   string `json:"retired_at"`
}

// Continuation is emitted when a task can be continued or when a
// continuation command creates a linked successor. Task records and sealed
// evidence remain authoritative for the detailed lifecycle.
type Continuation struct {
	Resumable       bool   `json:"resumable"`
	Mode            string `json:"mode"`
	PredecessorID   string `json:"predecessor_task_id,omitempty"`
	SessionSource   string `json:"session_source,omitempty"`
	ContinueCommand string `json:"continue_command,omitempty"`
	Reason          string `json:"reason,omitempty"`
}

// Recheck describes one immutable offline assessment while retaining
// the source task's original outcome and publication fields in Envelope.
type Recheck struct {
	Status               string                              `json:"status"`
	AssessmentID         string                              `json:"assessment_id"`
	SourceOutcomeSHA256  string                              `json:"source_outcome_sha256"`
	SourceSealSHA256     string                              `json:"source_seal_sha256"`
	SourceEvidenceSHA256 string                              `json:"source_evidence_sha256"`
	SourcePredicate      predicateref.PredicateRef           `json:"source_predicate"`
	Target               predicateref.PredicateRef           `json:"target"`
	ReportPath           string                              `json:"report_path"`
	Diagnostics          []outputdiagnostic.OutputDiagnostic `json:"diagnostics,omitempty"`
	Answer               *taskpayload.PayloadDescriptor      `json:"answer,omitempty"`
	AnswerPath           string                              `json:"answer_path,omitempty"`
}

// SupervisorControl describes Delegate-owned supervisor recovery
// without exposing executable paths, socket paths, or process diagnostics.
type SupervisorControl struct {
	Guidance             string                                    `json:"guidance,omitempty"`
	ClientFailures       []supervisorfailure.ClientFailure         `json:"client_failures,omitempty"`
	InstallationBinding  *installedbinding.BindingObservation      `json:"installation_binding,omitempty"`
	MigrationReadiness   string                                    `json:"migration_readiness,omitempty"`
	FirstBlocker         *supervisormaintenance.MaintenanceBlocker `json:"first_blocker,omitempty"`
	ObservedAt           string                                    `json:"observed_at,omitempty"`
	DiagnosticSnapshotAt string                                    `json:"diagnostic_snapshot_at,omitempty"`
	Action               string                                    `json:"action"`
	State                string                                    `json:"state"`
	LegacyReachability   string                                    `json:"legacy_reachability"`
	ActiveWork           string                                    `json:"active_work"`
	MigrationPhase       string                                    `json:"migration_phase,omitempty"`
	NextAction           string                                    `json:"next_action"`
	ReasonCode           string                                    `json:"reason_code,omitempty"`
	RuntimeRestart       *runtimerestart.Response                  `json:"runtime_restart,omitempty"`
	Upgrade              *supervisorupgrade.Response               `json:"upgrade,omitempty"`
}

type Stop struct {
	RequestID        string `json:"request_id,omitempty"`
	Cause            string `json:"cause,omitempty"`
	Requested        bool   `json:"requested"`
	Matched          bool   `json:"matched"`
	Attempted        bool   `json:"attempted"`
	Action           string `json:"action,omitempty"`
	NumericTaskID    *int64 `json:"numeric_task_id,omitempty"`
	Acknowledged     *bool  `json:"acknowledged,omitempty"`
	InFlight         bool   `json:"in_flight"`
	ObservedState    string `json:"observed_state"`
	Terminated       bool   `json:"terminated"`
	Message          string `json:"message,omitempty"`
	MessageTruncated bool   `json:"message_truncated,omitempty"`
}

type Pending struct {
	Kind string `json:"kind"`
}

const PendingLifetimeFinalization = "lifetime-finalization"

func New(command string) Envelope {
	response := Envelope{SchemaVersion: commandoutput.SchemaVersion, Command: command, Admission: task.AdmissionUnknown.String(), Liveness: task.LivenessUndetermined.String(), Publication: task.PublicationUnknown.String()}
	if command == "providers" || command == "capabilities" {
		response.WorkspaceSupport = workspaceview.Capabilities()
	}
	return response
}

func (r *Envelope) SetError(err error) {
	if err != nil {
		r.Error, r.ControlFact = err.Error(), FactOf(err)
	}
}

// FactOf returns the public form of the control fact that err carries, or nil.
// The owner of a fact says whether it still holds beside another fault.
func FactOf(err error) *ControlFact {
	var fact *controlfact.ControlFactError
	if !errors.As(err, &fact) || fact.OnlyWhole && !prooferr.ExplainsBelowClasses(fact, err) {
		return nil
	}
	return &ControlFact{ResourceKind: fact.ResourceKind, ResourceID: fact.ResourceID, FactKind: fact.FactKind, Name: fact.Name, ReasonCode: fact.ReasonCode, NextAction: fact.NextAction}
}
