package app

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/resultread"
	schedulercontract "github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/supervisor"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
	"github.com/hishamkaram/delegation-layer/internal/taskread"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspacescore "github.com/hishamkaram/delegation-layer/internal/workspaces"
)

const (
	// OutputSchemaVersion is the stable public control-response schema.
	OutputSchemaVersion = 1
	defaultPublisher    = "delegate"
	// MaxJSONResponseBytes is the ordinary public JSON response bound; schedule
	// show and guarded controls select their own presentation bounds. Only
	// diagnostic text may be shortened to fit.
	MaxJSONResponseBytes = task.MaxControlRecordSize
)

// ErrJSONResponseTooLarge reports that authority and descriptor fields alone
// cannot fit in the complete JSON response bound.
var ErrJSONResponseTooLarge = fmt.Errorf("%w: JSON response exceeds maximum permitted size", task.ErrControlRecordTooBig)

// Response is the bounded public control response. Payload and sealed raw
// output are described by immutable digests; live raw descriptors carry only
// rooted paths and availability. ResultRange contains only a bounded page after
// verification of the complete committed payload.
type ControlFactResponse struct {
	ResourceKind string `json:"resource_kind"`
	ResourceID   string `json:"resource_id,omitempty"`
	FactKind     string `json:"fact_kind"`
	Name         string `json:"name"`
	ReasonCode   string `json:"reason_code"`
	NextAction   string `json:"next_action"`
}

// SavedResult describes a verified caller-owned output, not a new task outcome.
type SavedResult = resultread.Saved

type Response struct {
	TaskObservation        *tasklifecycle.CurrentTaskObservation `json:"task_observation,omitempty"`
	TaskRead               *taskread.Response                    `json:"task_read,omitempty"`
	NativeRead             *NativeReadResponse                   `json:"native_read,omitempty"`
	Saved                  *SavedResult                          `json:"saved,omitempty"`
	ControlFact            *ControlFactResponse                  `json:"control_fact,omitempty"`
	ResultRange            *resultread.Range                     `json:"result_range,omitempty"`
	Settlement             *SettlementResponse                   `json:"settlement,omitempty"`
	TaskPrune              *TaskPruneResponse                    `json:"prune,omitempty"`
	ExecutionAssurance     *ExecutionAssuranceObservation        `json:"execution_assurance,omitempty"`
	Connector              *ConnectorResponse                    `json:"connector,omitempty"`
	LastProviderOutputAt   string                                `json:"last_provider_output_at,omitempty"`
	ProviderOutputActivity *taskdir.OutputActivity               `json:"provider_output_activity,omitempty"`
	Wait                   *WaitResponse                         `json:"wait,omitempty"`
	ScheduleHealth         *schedulercontract.Health             `json:"schedule_health,omitempty"`
	SchedulePolicy         *schedulercontract.QuotaPolicy        `json:"schedule_policy,omitempty"`
	Interaction            *task.InteractionState                `json:"interaction,omitempty"`
	Delivery               *task.InteractionDelivery             `json:"delivery,omitempty"`
	Events                 []task.InteractionEvent               `json:"events,omitempty"`
	Cursor                 *uint64                               `json:"cursor,omitempty"`
	SchemaVersion          int                                   `json:"schema_version"`
	Command                string                                `json:"command"`
	RootID                 string                                `json:"root_id,omitempty"`
	TaskID                 string                                `json:"task_id,omitempty"`
	TaskRecord             string                                `json:"task_record,omitempty"`
	Team                   *task.TeamContext                     `json:"team,omitempty"`
	ParentTaskID           string                                `json:"parent_task_id,omitempty"`
	Status                 string                                `json:"status,omitempty"`
	// History is "pruned" only for a task whose history retention retired.
	History           string                     `json:"history,omitempty"`
	Retirement        *RetirementResponse        `json:"retirement,omitempty"`
	Admission         string                     `json:"admission"`
	Liveness          string                     `json:"liveness"`
	Publication       string                     `json:"publication"`
	Outcome           *task.OutcomeRecord        `json:"outcome,omitempty"`
	Payload           *task.PayloadDescriptor    `json:"payload,omitempty"`
	Raw               []taskdir.LogDescriptor    `json:"raw,omitempty"`
	EvidenceSHA256    string                     `json:"evidence_sha256,omitempty"`
	Supervisor        *SupervisorResponse        `json:"supervisor,omitempty"`
	SupervisorControl *SupervisorControlResponse `json:"supervisor_control,omitempty"`
	SupervisorOwner   *SupervisorOwnerResponse   `json:"supervisor_owner,omitempty"`
	Stops             []StopResponse             `json:"stops,omitempty"`
	Stop              *StopResponse              `json:"stop,omitempty"`
	Pending           *PendingResponse           `json:"pending,omitempty"`
	Capability        *CapabilityReport          `json:"capability,omitempty"`
	Continuation      *ContinuationResponse      `json:"continuation,omitempty"`
	Failure           *DispatchFailureResponse   `json:"failure,omitempty"`
	ResourceAdmission *ResourceAdmissionResponse `json:"resource_admission,omitempty"`
	RuntimeSession    *RuntimeSessionResponse    `json:"runtime_session,omitempty"`
	Diagnostics       []task.OutputDiagnostic    `json:"diagnostics,omitempty"`
	Recheck           *RecheckResponse           `json:"recheck,omitempty"`
	Error             string                     `json:"error,omitempty"`
	ErrorTruncated    bool                       `json:"error_truncated,omitempty"`
	Workspace         *WorkspaceResponse         `json:"workspace,omitempty"`
	Workspaces        []WorkspaceResponse        `json:"workspaces,omitempty"`
	WorkspaceCursor   string                     `json:"workspace_cursor,omitempty"`
	WorkspaceSupport  *WorkspaceSupportReport    `json:"workspace_support,omitempty"`
	Checkpoint        *CheckpointResponse        `json:"checkpoint,omitempty"`
	// Checkpoints is set only by a successful list. The pointer keeps an
	// empty page as [] there while every other command omits the field.
	Checkpoints        *[]workspacescore.CheckpointDescription `json:"checkpoints,omitempty"`
	CheckpointCursor   string                                  `json:"checkpoint_cursor,omitempty"`
	Schedule           *ScheduleResponse                       `json:"schedule,omitempty"`
	Schedules          *[]ScheduleListRow                      `json:"schedules,omitempty"`
	ScheduleCursor     string                                  `json:"schedule_cursor,omitempty"`
	ScheduleWarnings   []ScheduleWarning                       `json:"schedule_warnings,omitempty"`
	ScheduleHistory    *ScheduleHistoryResponse                `json:"schedule_history,omitempty"`
	ScheduleExecution  *ScheduleExecutionResponse              `json:"schedule_execution,omitempty"`
	ScheduleQueryError *ScheduleQueryErrorResponse             `json:"schedule_query_error,omitempty"`
	Scheduler          *SchedulerResponse                      `json:"scheduler,omitempty"`
}

// RetirementResponse is the archival synopsis kept by a task's retirement
// record. It is not an outcome or liveness observation: those records were
// removed with the task.
type RetirementResponse struct {
	ClosureKind string `json:"closure_kind"`
	Publication string `json:"publication"`
	ClosedAt    string `json:"closed_at"`
	RetiredAt   string `json:"retired_at"`
}

// DispatchFailureResponse gives an agent a stable recovery decision without
// exposing supervisor paths or raw process diagnostics.
type DispatchFailureResponse struct {
	Code            string                     `json:"code"`
	ReasonCode      string                     `json:"reason_code,omitempty"`
	Stage           string                     `json:"stage"`
	NextAction      string                     `json:"next_action"`
	RecoveryCommand string                     `json:"recovery_command,omitempty"`
	Inspection      *InspectionFailureResponse `json:"inspection,omitempty"`
	// RetryAfterSeconds is an advisory delay for a retry_later next action.
	RetryAfterSeconds int `json:"retry_after_seconds,omitempty"`
}

// InspectionFailureResponse retains bounded, path-free evidence about an
// admission inspection failure. The task ID addresses its durable journal
// under the caller's existing state root without exposing that root.
type InspectionFailureResponse struct {
	Class         string `json:"class"`
	DeadlineState string `json:"deadline_state"`
	JournalTaskID string `json:"journal_task_id,omitempty"`
}

// ContinuationResponse is emitted when a task can be continued or when a
// continuation command creates a linked successor. Task records and sealed
// evidence remain authoritative for the detailed lifecycle.
type ContinuationResponse struct {
	Resumable       bool   `json:"resumable"`
	Mode            string `json:"mode"`
	PredecessorID   string `json:"predecessor_task_id,omitempty"`
	SessionSource   string `json:"session_source,omitempty"`
	ContinueCommand string `json:"continue_command,omitempty"`
	Reason          string `json:"reason,omitempty"`
}

// RecheckResponse describes one immutable offline assessment while retaining
// the source task's original outcome and publication fields in Response.
type RecheckResponse struct {
	Status               string                  `json:"status"`
	AssessmentID         string                  `json:"assessment_id"`
	SourceOutcomeSHA256  string                  `json:"source_outcome_sha256"`
	SourceSealSHA256     string                  `json:"source_seal_sha256"`
	SourceEvidenceSHA256 string                  `json:"source_evidence_sha256"`
	SourcePredicate      task.PredicateRef       `json:"source_predicate"`
	Target               task.PredicateRef       `json:"target"`
	ReportPath           string                  `json:"report_path"`
	Diagnostics          []task.OutputDiagnostic `json:"diagnostics,omitempty"`
	Answer               *task.PayloadDescriptor `json:"answer,omitempty"`
	AnswerPath           string                  `json:"answer_path,omitempty"`
}

type SupervisorResponse = tasklifecycle.SupervisorObservation

// SupervisorControlResponse describes Delegate-owned supervisor recovery
// without exposing executable paths, socket paths, or process diagnostics.
type SupervisorControlResponse struct {
	ClientFailures       []SupervisorUpgradeClientFailure  `json:"client_failures,omitempty"`
	InstallationBinding  *installation.BindingObservation  `json:"installation_binding,omitempty"`
	MigrationReadiness   string                            `json:"migration_readiness,omitempty"`
	FirstBlocker         *supervisor.MaintenanceBlocker    `json:"first_blocker,omitempty"`
	ObservedAt           string                            `json:"observed_at,omitempty"`
	DiagnosticSnapshotAt string                            `json:"diagnostic_snapshot_at,omitempty"`
	Action               string                            `json:"action"`
	State                string                            `json:"state"`
	LegacyReachability   string                            `json:"legacy_reachability"`
	ActiveWork           string                            `json:"active_work"`
	MigrationPhase       string                            `json:"migration_phase,omitempty"`
	NextAction           string                            `json:"next_action"`
	ReasonCode           string                            `json:"reason_code,omitempty"`
	RuntimeRestart       *SupervisorRuntimeRestartResponse `json:"runtime_restart,omitempty"`
	Upgrade              *SupervisorUpgradeResponse        `json:"upgrade,omitempty"`
}

type StopResponse struct {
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

type PendingResponse struct {
	Kind string `json:"kind"`
}

const pendingLifetimeFinalization = "lifetime-finalization"

type commandResult struct {
	response        Response
	code            int
	err             error
	connectorOutput connectorOutputPolicy
}
