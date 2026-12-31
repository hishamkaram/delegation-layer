package projected

import (
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logdescriptor"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/resumption"
)

type PendingKind string

const (
	PendingSupervisor           PendingKind = "supervisor-command"
	PendingLifetimeFinalization PendingKind = "lifetime-finalization"
	PendingInteraction          PendingKind = "interaction"
	PendingPublication          PendingKind = "publication"
)

// Observation is a detached view of task journals and completed observations.
// It carries no authorization or mutable runtime owner. Each workflow keeps
// its transient observation locally; durable records remain authoritative.
type Observation struct {
	OperatorDisposition   *taskdisposition.OperatorDispositionRecord
	CancelledBeforeLaunch bool
	// Deferral describes this attempt only. A later attempt gets its own
	// preparation; this output never grants or suppresses its mutations.
	MaintenanceDeferred bool
	MaintenanceError    error
	Admission           task.Admission
	AdmissionObserved   bool
	Liveness            task.Liveness
	LivenessObserved    bool
	Inspection          *taskfacts.TaskInspection
	Interaction         *taskinteraction.InteractionState
	// InteractionProvider asks the questions in Interaction.
	InteractionProvider string
	Raw                 []logdescriptor.LogDescriptor
	Supervisor          *queueview.SupervisorObservation
	Stops               []taskfacts.StopRecord
	StopsRead           bool
	Pending             PendingKind
	Continuation        *resumption.ContinuationOffer
}

// Interrupted reports a closure-proven interruption that can never publish.
func (o Observation) Interrupted() bool {
	return o.Continuation != nil && o.Continuation.Cause == resumption.ContinuationInterrupted
}
