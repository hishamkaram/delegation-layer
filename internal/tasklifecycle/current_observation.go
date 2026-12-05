package tasklifecycle

import (
	"context"
	"errors"
	"os"
	"time"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorcore "github.com/hishamkaram/delegation-layer/internal/supervisor"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

var ErrCurrentSupervisorUnavailable = errors.New("current task supervisor is unavailable; observation did not repair or start it")

// CurrentTaskReader grants only existing-record reads. Taskdir remains the sole
// authority for validating records and native closure; observation owns no state.
type CurrentTaskReader interface {
	PassiveTaskReader
	ReadTaskReadRecords(context.Context, string) (taskdir.TaskReadRecords, error)
	ReadTaskOutputActivity(context.Context, string) (*taskdir.OutputActivity, error)
	ReadTaskInteractionState(context.Context, string) (*task.InteractionState, error)
	ReadConnectorExecutionClosureContext(context.Context, string) (taskdir.ConnectorExecutionClosureObservation, error)
	ReadTaskContinuationSession(context.Context, string) (*task.ProviderRefRecord, bool, error)
	ReadTaskRunnerReleased(context.Context, string) (bool, error)
	ReadTaskManagedRunnerMigration(context.Context, string) (bool, error)
}

type CurrentQueueReader interface {
	ObserveQueue(context.Context, taskdir.TaskReadRecords, *task.SupervisorReceipt) (pueue.Observation, error)
}

// CurrentTaskObservation is a dated projection. Queue state and historical
// provider activity never manufacture current provider liveness or closure.
type CurrentTaskObservation struct {
	Version        int                          `json:"version"`
	ObservedAt     string                       `json:"observed_at"`
	Source         string                       `json:"source"`
	Admission      string                       `json:"admission"`
	Liveness       string                       `json:"liveness"`
	Publication    string                       `json:"publication"`
	Status         string                       `json:"status,omitempty"`
	FailureCode    string                       `json:"failure_code,omitempty"`
	Queue          *CurrentQueueObservation     `json:"queue,omitempty"`
	Provider       CurrentProviderObservation   `json:"provider"`
	Interaction    *task.InteractionState       `json:"interaction,omitempty"`
	Continuation   *CurrentContinuation         `json:"continuation,omitempty"`
	Stops          []CurrentStopObservation     `json:"stops"`
	Outcome        *task.OutcomeRecord          `json:"outcome,omitempty"`
	EvidenceSHA256 string                       `json:"evidence_sha256,omitempty"`
	Closure        CurrentClosureObservation    `json:"closure"`
	Execution      *CurrentExecutionObservation `json:"execution,omitempty"`
	Attention      *CurrentAttention            `json:"attention,omitempty"`
}

// CurrentExecutionObservation reports only validated canonical execution records.
// A missing intent remains unrecorded; effective containment is never inferred.
type CurrentExecutionObservation struct {
	Permission       string                 `json:"permission"`
	Interactive      bool                   `json:"interactive,omitempty"`
	PermissionIntent *task.PermissionIntent `json:"permission_intent,omitempty"`
	EffectiveConfig  task.EffectiveConfig   `json:"effective_config"`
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
	Request     *task.StopRequestRecord  `json:"request"`
	Observation *task.StopObservedRecord `json:"observation,omitempty"`
}

type CurrentClosureObservation struct {
	State         string                                `json:"state"`
	Kind          taskdir.ConnectorClosureKind          `json:"kind,omitempty"`
	Reference     string                                `json:"reference,omitempty"`
	PendingReason taskdir.ConnectorClosurePendingReason `json:"pending_reason,omitempty"`
}

type CurrentContinuation struct {
	Resumable         bool                      `json:"resumable"`
	Mode              string                    `json:"mode"`
	PredecessorTaskID string                    `json:"predecessor_task_id,omitempty"`
	SessionSource     ContinuationSessionSource `json:"session_source,omitempty"`
	Reason            string                    `json:"reason,omitempty"`
}

type CurrentAttention struct {
	Code       string `json:"code"`
	NextAction string `json:"next_action"`
}

// ObserveCurrentTaskContext never calls StatusContext, recovery, collection,
// durable receipt creation, stop updates, or any task process control method.
func ObserveCurrentTaskContext(ctx context.Context, reader CurrentTaskReader, queue CurrentQueueReader, catalog commonprovider.Catalog, id string) (result CurrentTaskObservation, resultErr error) {
	if ctx == nil {
		return result, context.Canceled
	}
	facts, passive, err := ReadPassiveTaskObservation(ctx, reader, id)
	if err != nil {
		return result, err
	}
	if !facts.Exists {
		return result, os.ErrNotExist
	}
	result, err = currentStoredObservation(facts, passive)
	if err != nil {
		return result, err
	}
	result.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	records, err := reader.ReadTaskReadRecords(ctx, id)
	if err != nil {
		return result, err
	}
	if err = readCurrentTaskDetails(ctx, reader, records, &result); err != nil {
		return result, err
	}
	result.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if facts.Submission != nil && result.Closure.State != "closed" {
		if queue == nil {
			return result, ErrCurrentSupervisorUnavailable
		}
		observed, observeErr := observeCurrentQueue(ctx, queue, records, facts.Receipt)
		if observeErr != nil {
			return result, observeErr
		}
		view := DescribeSupervisor(observed)
		result.Queue = &CurrentQueueObservation{ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Matched: view.Matched, State: view.State, NumericTaskID: view.NumericTaskID}
		if observed.Matched {
			result.Admission = task.AdmissionAdmitted.String()
		}
	}
	result.Continuation, err = readCurrentContinuation(ctx, reader, records, facts, catalog)
	if err != nil {
		return result, err
	}
	if result.Interaction != nil && InteractionWaiting(result.Interaction) {
		result.Attention = &CurrentAttention{Code: "clarification_waiting", NextAction: "reply_to_request"}
	}
	result.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return result, ctx.Err()
}

func observeCurrentQueue(ctx context.Context, queue CurrentQueueReader, records taskdir.TaskReadRecords, receipt *task.SupervisorReceipt) (pueue.Observation, error) {
	queueContext, cancelQueue := currentQueueObservationContext(ctx)
	defer cancelQueue()
	observed, err := queue.ObserveQueue(queueContext, records, receipt)
	// Capture expiry before our own cancel and reject even a late nil error.
	return observed, errors.Join(err, queueContext.Err())
}

// Current reads must revalidate their root before releasing even dated facts.
// Reserve at most one second, or a quarter of the remaining total control
// budget, for that final guard. Only the queue phase gets the earlier deadline;
// caller cancellation and the original total deadline remain authoritative.
func currentQueueObservationContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if deadline, finite := ctx.Deadline(); finite {
		if remaining := time.Until(deadline); remaining > 0 {
			reserve := min(time.Second, remaining/4)
			return context.WithDeadline(ctx, deadline.Add(-reserve))
		}
	}
	return context.WithCancel(ctx)
}

func currentStoredObservation(facts taskdir.TaskEvidence, passive PassiveTaskObservation) (CurrentTaskObservation, error) {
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
	return result, nil
}

func readCurrentTaskDetails(ctx context.Context, reader CurrentTaskReader, records taskdir.TaskReadRecords, result *CurrentTaskObservation) error {
	id := records.Request.TaskID
	result.Execution = &CurrentExecutionObservation{Permission: records.Request.Mode, Interactive: records.Request.RequestedConfig.Interactive, PermissionIntent: records.Request.RequestedConfig.ClonePermissionIntent(), EffectiveConfig: task.CloneEffectiveConfig(records.Meta.EffectiveConfig)}
	activity, err := reader.ReadTaskOutputActivity(ctx, id)
	if err != nil {
		return err
	}
	if activity != nil {
		result.Provider.LastOutputAt, result.Provider.ActivitySource = activity.LastProviderOutputAt, activity.Source
	}
	result.Interaction, err = reader.ReadTaskInteractionState(ctx, id)
	if err != nil {
		return err
	}
	closure, err := reader.ReadConnectorExecutionClosureContext(ctx, id)
	if err != nil {
		return err
	}
	result.Closure.PendingReason = closure.PendingReason
	if closure.Proof != nil {
		result.Closure = CurrentClosureObservation{State: "closed", Kind: closure.Proof.Kind, Reference: closure.Proof.ReferenceSHA256}
		result.Liveness, result.Provider.Liveness = task.LivenessEnded.String(), task.LivenessEnded.String()
	}
	return nil
}

func readCurrentContinuation(ctx context.Context, reader CurrentTaskReader, records taskdir.TaskReadRecords, facts taskdir.TaskEvidence, catalog commonprovider.Catalog) (*CurrentContinuation, error) {
	// An accepted outcome is the ordinary predecessor handoff evidence. Only
	// unpublished turns require interruption/budget closure, and a sealed turn
	// must be collected first. The offer never releases a session claim.
	if facts.Inspection == nil || facts.Inspection.Outcome == nil {
		if facts.Seal != nil {
			return nil, nil
		}
		closure, err := task.ResolveLifetimeClosure(facts.Lifetime)
		if err != nil || (!closure.Closed() && !HasTerminatedBudgetStop(facts.Stops)) {
			return nil, err
		}
	}
	identity, absent, err := reader.ReadTaskContinuationSession(ctx, records.Request.TaskID)
	if err != nil {
		return nil, err
	}
	_, source, err := continuationSessionFromEvidence(records.Request, identity, absent)
	if errors.Is(err, errPredecessorSessionAbsent) {
		source, err = "", nil
	}
	if err != nil {
		return nil, err
	}
	released, err := reader.ReadTaskRunnerReleased(ctx, records.Request.TaskID)
	if err != nil {
		return nil, err
	}
	launch, err := readCurrentContinuationLaunch(ctx, reader, records)
	if err != nil {
		return nil, err
	}
	cause := currentContinuationCause(facts)

	offer := continuationOffer(records.Request, catalog, continuationOfferFacts{cause: cause, source: source, launch: launch, runnerReleased: released})
	for _, stop := range facts.Stops {
		if stop.Request != nil && stop.Request.Cause == "user" {
			offer = withUserCancellation(*offer)
		}
	}
	return &CurrentContinuation{Resumable: offer.Resumable, Mode: offer.Mode, PredecessorTaskID: offer.PredecessorID, SessionSource: offer.SessionSource, Reason: offer.Reason}, nil
}

func readCurrentContinuationLaunch(ctx context.Context, reader CurrentTaskReader, records taskdir.TaskReadRecords) (continuationLaunch, error) {
	ownership := supervisorcore.PersistedRunnerOwnership(records.StateRoot, records.Meta)
	if records.Meta.RunnerOwnership == "" {
		migrated, readErr := reader.ReadTaskManagedRunnerMigration(ctx, records.Request.TaskID)
		if readErr != nil {
			return continuationLaunch{}, readErr
		}
		if migrated {
			ownership = task.RunnerOwnershipManaged
		}
	}
	return continuationLaunch{runner: records.Meta.RunnerExecutable, commandRunner: TimeoutContinuationCommandRunner(records.Meta, ownership), supervisor: savedSupervisor(records.Meta), stateRecorded: records.Meta.EnvironmentRecorded || len(records.Meta.Environment) > 0}, nil
}

func currentContinuationCause(facts taskdir.TaskEvidence) ContinuationCause {
	if HasTerminatedBudgetStop(facts.Stops) {
		return timeoutContinuationCause(facts.Stops)
	}
	if termination := facts.Lifetime.Termination; termination != nil {
		switch termination.Cause {
		case task.LifetimeTerminationBudget:
			return ContinuationTimedOut
		case task.StopCauseOutputSilence:
			return ContinuationIdleTimedOut
		}
	}
	return ContinuationInterrupted
}

// continuationSessionFromEvidence is the shared session selection policy for
// admission and read-only observation. Only validated record absence permits
// use of the predecessor's recorded input session.
func continuationSessionFromEvidence(predecessor *task.TaskRecord, identity *task.ProviderRefRecord, absent bool) (*task.PriorSession, ContinuationSessionSource, error) {
	if predecessor == nil {
		return nil, "", task.ErrInvariantFault
	}
	if identity != nil {
		return &task.PriorSession{Provider: identity.Provider, ConversationID: identity.ConversationID, PredecessorTaskID: predecessor.TaskID}, ContinuationSessionObserved, nil
	}
	if !absent {
		return nil, "", task.ErrEvidenceFault
	}
	if requested := predecessor.PriorSession; requested != nil {
		return &task.PriorSession{Provider: requested.Provider, ConversationID: requested.ConversationID, PredecessorTaskID: predecessor.TaskID}, ContinuationSessionRecordedInput, nil
	}
	return nil, "", errPredecessorSessionAbsent
}

// NativeCurrentQueue opens only a validated existing supervisor. It owns and
// joins its finite status command; no returned client escapes this call.
type NativeCurrentQueue struct {
	Root       string
	Options    pueue.Options
	SelectPair pueue.CompatiblePairSelector
}

func (q NativeCurrentQueue) ObserveQueue(ctx context.Context, records taskdir.TaskReadRecords, receipt *task.SupervisorReceipt) (observed pueue.Observation, resultErr error) {
	options := supervisorcore.OptionsWithEnvironment(q.Options, records.Meta.Environment)
	var client *pueue.Client
	var err error
	if pueue.IsPrivateConfig(q.Root, records.Meta.SupervisorConfig.ConfigPath) {
		client, err = pueue.ProbeSavedPrivateTaskObservation(ctx, q.Root, records.Meta.SupervisorConfig, options, q.SelectPair)
	} else {
		client, err = pueue.BindSaved(ctx, records.Meta.SupervisorConfig, options)
	}
	if client != nil {
		defer func() { resultErr = errors.Join(resultErr, client.CloseAfterPending(resultErr)) }()
	}
	if err != nil {
		return observed, err
	}
	if client == nil {
		return observed, ErrCurrentSupervisorUnavailable
	}
	return client.ReconcileStatus(ctx, TaskIdentity(records.Request, records.Meta, records.SpecSHA256, records.MetaSHA256, receipt))
}
