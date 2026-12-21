package currentview

import (
	"github.com/hishamkaram/delegation-layer/internal/task"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskpermission "github.com/hishamkaram/delegation-layer/internal/task/permission"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/outputactivity"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/interactionview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/readiness"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
)

// CurrentTaskObservation is a dated projection. Queue state and historical
// provider activity never manufacture current provider liveness or closure.
type CurrentTaskObservation struct {
	Version        int                               `json:"version"`
	ObservedAt     string                            `json:"observed_at"`
	Source         string                            `json:"source"`
	Admission      string                            `json:"admission"`
	Liveness       string                            `json:"liveness"`
	Publication    string                            `json:"publication"`
	Status         string                            `json:"status,omitempty"`
	FailureCode    string                            `json:"failure_code,omitempty"`
	Queue          *CurrentQueueObservation          `json:"queue,omitempty"`
	Provider       CurrentProviderObservation        `json:"provider"`
	Interaction    *taskinteraction.InteractionState `json:"interaction,omitempty"`
	Continuation   *CurrentContinuation              `json:"continuation,omitempty"`
	Stops          []CurrentStopObservation          `json:"stops"`
	Outcome        *taskoutcome.OutcomeRecord        `json:"outcome,omitempty"`
	EvidenceSHA256 string                            `json:"evidence_sha256,omitempty"`
	Closure        CurrentClosureObservation         `json:"closure"`
	Execution      *CurrentExecutionObservation      `json:"execution,omitempty"`
	Attention      *CurrentAttention                 `json:"attention,omitempty"`
}

// CurrentExecutionObservation reports only validated canonical execution records.
// A missing intent remains unrecorded; effective containment is never inferred.
type CurrentExecutionObservation struct {
	Permission       string                           `json:"permission"`
	Interactive      bool                             `json:"interactive,omitempty"`
	PermissionIntent *taskpermission.PermissionIntent `json:"permission_intent,omitempty"`
	EffectiveConfig  effectivepolicy.EffectiveConfig  `json:"effective_config"`
}

type CurrentQueueObservation struct {
	ObservedAt    string `json:"observed_at"`
	Matched       bool   `json:"matched"`
	State         string `json:"state"`
	NumericTaskID *int64 `json:"numeric_task_id,omitempty"`
}

type CurrentProviderObservation struct {
	StartedAt      string `json:"started_at,omitempty"`
	LastOutputAt   string `json:"last_output_at,omitempty"`
	ActivitySource string `json:"activity_source,omitempty"`
	Liveness       string `json:"liveness"`
}

type CurrentStopObservation struct {
	Request     *stoprecord.StopRequestRecord  `json:"request"`
	Observation *stoprecord.StopObservedRecord `json:"observation,omitempty"`
}

type CurrentClosureObservation struct {
	State         string                                         `json:"state"`
	Kind          executionclosure.ConnectorClosureKind          `json:"kind,omitempty"`
	Reference     string                                         `json:"reference,omitempty"`
	PendingReason executionclosure.ConnectorClosurePendingReason `json:"pending_reason,omitempty"`
}

type CurrentAttention struct {
	Code       string `json:"code"`
	NextAction string `json:"next_action"`
}

type CurrentContinuation struct {
	Resumable         bool                                 `json:"resumable"`
	Mode              string                               `json:"mode"`
	PredecessorTaskID string                               `json:"predecessor_task_id,omitempty"`
	SessionSource     sessionref.ContinuationSessionSource `json:"session_source,omitempty"`
	Reason            string                               `json:"reason,omitempty"`
}

// Stored projects the recorded observations available before any optional reads.
func Stored(facts taskfacts.TaskEvidence, passive readiness.PassiveTaskObservation) CurrentTaskObservation {
	result := CurrentTaskObservation{
		Version: 1, Source: "native_current", Admission: passive.Admission.String(), Liveness: task.LivenessUndetermined.String(), Publication: passive.Publication.String(), Status: passive.Status, FailureCode: passive.FailureCode,
		Provider: CurrentProviderObservation{Liveness: task.LivenessUndetermined.String()}, Stops: []CurrentStopObservation{}, Closure: CurrentClosureObservation{State: "unproven"},
	}
	if facts.Started != nil {
		result.Provider.StartedAt = facts.Started.StartedAt
	}
	for _, stop := range facts.Stops {
		result.Stops = append(result.Stops, CurrentStopObservation{Request: stop.Request, Observation: stop.Observation})
	}
	if facts.Inspection != nil {
		result.Outcome = facts.Inspection.Outcome
	}
	if result.Outcome != nil {
		result.EvidenceSHA256 = result.Outcome.EvidenceSHA256
	}
	return result
}

func (result *CurrentTaskObservation) ObserveExecution(records taskfacts.TaskReadRecords) {
	result.Execution = &CurrentExecutionObservation{Permission: records.Request.Mode, Interactive: records.Request.RequestedConfig.Interactive, PermissionIntent: records.Request.RequestedConfig.ClonePermissionIntent(), EffectiveConfig: effectivepolicy.CloneEffectiveConfig(records.Meta.EffectiveConfig)}
}

func (result *CurrentTaskObservation) ObserveActivity(activity *outputactivity.OutputActivity) {
	if activity != nil {
		result.Provider.LastOutputAt, result.Provider.ActivitySource = activity.LastProviderOutputAt, activity.Source
	}
}

func (result *CurrentTaskObservation) ObserveClosure(closure executionclosure.ConnectorExecutionClosureObservation) {
	result.Closure.PendingReason = closure.PendingReason
	if closure.Proof != nil {
		result.Closure = CurrentClosureObservation{State: "closed", Kind: closure.Proof.Kind, Reference: closure.Proof.ReferenceSHA256}
		result.Liveness, result.Provider.Liveness = task.LivenessEnded.String(), task.LivenessEnded.String()
	}
}

func (result *CurrentTaskObservation) ObserveQueue(view *queueview.SupervisorObservation, at string) {
	result.Queue = &CurrentQueueObservation{ObservedAt: at, Matched: view.Matched, State: view.State, NumericTaskID: view.NumericTaskID}
	if view.Matched {
		result.Admission = task.AdmissionAdmitted.String()
	}
}

func (result *CurrentTaskObservation) ObserveAttention() {
	if result.Interaction != nil && interactionview.InteractionWaiting(result.Interaction) {
		result.Attention = &CurrentAttention{Code: "clarification_waiting", NextAction: "reply_to_request"}
	}
}
