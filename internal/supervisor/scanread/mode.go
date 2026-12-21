// Package scanread selects the evidence a supervisor scan may use.
// Callers choose the purpose of the scan. Stores own proof, locks and memo writes.
package scanread

import (
	"context"
	"fmt"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/settlementnative"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

// Mode says what a quiescence scan's caller does with the
// closures the scan accepts. A caller that acts on the result has them proven
// durable; a report such as status or a repair-context check neither syncs
// nor writes.
type Mode int

const (
	// Observe reports closure: no barrier and no write.
	Observe Mode = iota
	// Prove serves a caller that acts on the answer outside the task
	// store: accepted closures are proven durable and nothing is written.
	Prove
	// Record serves a mutating maintenance owner: it proves and may
	// also record derived closure memos.
	Record
)

// proves reports whether the scan's caller acts on the closures it accepts.
func (recording Mode) proves() bool {
	return recording != Observe
}

// ControlReading is the same choice for a control journal reader.
func (recording Mode) ControlReading() taskdir.ControlReading {
	if recording.proves() {
		return taskdir.ProveControlReads
	}
	return taskdir.ObserveControlReads
}

// FromControl maps journal evidence to a scan that cannot record memos.
func FromControl(reading taskdir.ControlReading) Mode {
	if reading == taskdir.ProveControlReads {
		return Prove
	}
	return Observe
}

// TaskClosure is the only read that can record a derived memo.
func (recording Mode) TaskClosure(ctx context.Context, store *taskdir.Store, id string) (executionclosure.ConnectorExecutionClosureObservation, error) {
	// A report observes the closure and issues no proof. A caller that acts
	// on it has the closure's files proven; only a maintenance owner also
	// records a memo.
	var read func(context.Context, string) (executionclosure.ConnectorExecutionClosureObservation, error)
	switch recording {
	case Observe:
		read = store.ReadTaskExecutionClosureContext
	case Prove:
		read = store.ProveTaskExecutionClosureWithoutMemoContext
	case Record:
		read = store.ProveTaskExecutionClosureContext
	default:
		return executionclosure.ConnectorExecutionClosureObservation{}, fmt.Errorf("%w: unknown closure recording %d", task.ErrInvariantFault, recording)
	}
	return read(ctx, id)
}

// InspectEndedTask reads the task's own records. A mutating owner removes
// or migrates the row on a terminal result, so it proves what it read.
func (recording Mode) InspectEndedTask(ctx context.Context, td *taskdir.TaskDir) (*taskfacts.TaskInspection, error) {
	if recording.proves() {
		return td.InspectDurableContext(ctx)
	}
	return td.InspectContext(ctx)
}

// UnpublishedTaskClosure reads closure without assuming an outcome was published.
func (recording Mode) UnpublishedTaskClosure(ctx context.Context, td *taskdir.TaskDir) error {
	if recording.proves() {
		_, err := guardianclosure.ReadDurableClosureProof(ctx, td)
		return err
	}
	_, err := guardianclosure.ReadClosureProof(ctx, td)
	return err
}

// Receipt selects the evidence required even for a migration refusal.
func (recording Mode) Receipt(td *taskdir.TaskDir) (*supervisorreceipt.SupervisorReceipt, error) {
	// A migration acts on the receipt's verdict, including a mismatch
	// refusal, so it proves the receipt first; a report reads it passively.
	readReceipt := td.ReadSupervisorReceipt
	if recording.proves() {
		readReceipt = td.ReadDurableSupervisorReceipt
	}
	return readReceipt()
}

// Inspection opens the operation in the scan's mode. Its caller owns Close.
func (recording Mode) Inspection(ctx context.Context, store *taskdir.Store, taskID string) (*inspectionop.Operation, error) {
	// Only a proving scan acts on the operation; a report describes it.
	load := inspectionop.LoadOperationReportContext
	if recording.proves() {
		load = inspectionop.LoadOperationContext
	}
	return load(ctx, store, taskID)
}

// PermissionReader binds the task before the caller acquires its maintenance lease.
func (recording Mode) PermissionReader(td *taskdir.TaskDir) func(context.Context, taskdisposition.OperatorDispositionQueue, settlementnative.OperatorDispositionNative) (bool, error) {
	permission := td.ReadSupervisorMaintenancePermissionContext
	if recording.proves() {
		permission = td.ProveSupervisorMaintenancePermissionContext
	}
	return permission
}

// MaintenanceGenerationMatches evaluates a match under the existing generation lock.
func (recording Mode) MaintenanceGenerationMatches(ctx context.Context, root string, saved, current supervisorref.SupervisorRef) (bool, error) {
	generationMatches := pueue.PrivateSupervisorMaintenanceGenerationMatchesWithLock
	if recording.proves() {
		generationMatches = pueue.ProvePrivateSupervisorMaintenanceGenerationMatchesWithLock
	}
	return generationMatches(ctx, root, saved, current)
}

// MigrationMatches lets the scan's caller choose the answer it can
// use: one that acts on a match from the private store has it proven durable.
func (recording Mode) MigrationMatches(stateRoot string, current, candidate supervisorref.SupervisorRef) (bool, error) {
	if supervisorref.SameSupervisorIdentity(current, candidate) {
		return true, nil
	}
	if recording.proves() {
		return generationhistory.ProveMatches(stateRoot, candidate)
	}
	return generationhistory.Matches(stateRoot, candidate)
}
