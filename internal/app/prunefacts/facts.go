// Package prunefacts observes the external owners that can pin a task.
// The retention package decides eligibility from those observations.
package prunefacts

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/custody"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueidentity"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/retention"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	schedulestorage "github.com/hishamkaram/delegation-layer/internal/scheduler/storage"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
)

// Observation states reported for an owner read once per batch or run.
const (
	Observed    = "observed"
	Absent      = "absent"
	Unavailable = "unavailable"
)

// Queue is one complete snapshot of the root's private supervisor
// queue. Only an observed snapshot can prove that a task has no row.
type Queue struct {
	observed bool
	rows     map[string]bool
}

// QueueFromJobs indexes ordinary task rows by task ID. A managed label
// that is not a canonical task identity invalidates the whole snapshot, so it
// can never prove a row absent.
func QueueFromJobs(rootID string, jobs []queuestatus.Job) Queue {
	rows := make(map[string]bool, len(jobs))
	for _, job := range jobs {
		if job.Label == nil {
			continue
		}
		id, managed, inspectionWorker, err := queueidentity.TaskID(*job.Label, rootID)
		if err != nil {
			return Queue{}
		}
		if managed && !inspectionWorker {
			rows[id] = true
		}
	}
	return Queue{observed: true, rows: rows}
}

// State returns the queue observation for the command report.
func (q Queue) State() string {
	if q.observed {
		return Observed
	}
	return Unavailable
}

// occurrences is the scheduler store's read port. A nil reader means the
// store state is fixed for the run by state.
type occurrences interface {
	GetOccurrence(ctx context.Context, taskID string) (scheduleoccurrence.Occurrence, error)
}

// Schedule holds a run's read-only view. Its zero value is unavailable.
type Schedule struct {
	reader occurrences
	state  string
}

// OpenSchedule opens the scheduler store read-only once per invocation. An
// absent store has no occurrences; any other failure leaves the schedule
// unavailable so affected tasks are refused, never assumed unscheduled.
// The command calls the returned close function on every successful open.
func OpenSchedule(ctx context.Context, root string, registry predicate.Registry) (Schedule, func() error, error) {
	noClose := func() error { return nil }
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry)
	if err != nil {
		return Schedule{}, noClose, err
	}
	store, err := schedulestorage.OpenReadOnly(ctx, reader)
	switch {
	case err == nil:
		return Schedule{reader: store, state: Observed}, func() error { return errors.Join(store.Close(), reader.Close()) }, nil
	case task.RecordAbsent(err):
		return Schedule{state: Absent}, reader.Close, nil
	case Interrupted(ctx, err):
		return Schedule{}, noClose, errors.Join(err, reader.Close())
	default:
		return Schedule{}, reader.Close, nil
	}
}

// State returns the scheduler observation for the command report.
func (s Schedule) State() string {
	if s.state == "" {
		return Unavailable
	}
	return s.state
}

// guard gathers the external retirement facts from their owners.
// The task store calls it while it holds the task's exclusions, so it takes no
// task or maintenance lock: it reads through a separate lock-free task handle.
type guard struct {
	store    *taskdir.Store
	queue    Queue
	schedule Schedule
}

// NewGuard pairs a batch's queue snapshot with the invocation's schedule.
// The caller owns both store lifetimes and the supervisor lease.
func NewGuard(store *taskdir.Store, queue Queue, schedule Schedule) taskdir.RetirementGuard {
	return guard{store: store, queue: queue, schedule: schedule}
}

func (g guard) TaskRetirementFactsContext(ctx context.Context, id string) (facts retention.ExternalFacts, resultErr error) {
	td, err := g.store.OpenTask(id)
	if err != nil {
		return facts, err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	_, meta, _, _, err := td.PreparedIdentity()
	if err != nil {
		return facts, err
	}
	facts.QueueRow = g.queueRow(id, meta)
	if facts.CustodyReleasePending, err = custodyFact(ctx, td); err != nil {
		return facts, err
	}
	if facts.Schedule, err = g.scheduleFact(ctx, id); err != nil {
		return facts, err
	}
	registered, err := workspaceresource.TaskRegistrationPresent(ctx, g.store, id)
	if err != nil {
		return facts, err
	}
	facts.WorkspaceRegistration = observed(registered)
	return facts, nil
}

// queueRow proves absence only for a task bound to this root's private
// supervisor, whose rows all live in the snapshotted queue.
func (g guard) queueRow(id string, meta *metarecord.MetaRecord) retention.Observation {
	if !g.queue.observed || !supervisorroot.IsPrivateConfig(g.store.Root, meta.SupervisorConfig.ConfigPath) {
		return retention.ObservationUnavailable
	}
	return observed(g.queue.rows[id])
}

// custodyFact reports remaining legacy custody work. A pool that cannot be
// read is unavailable, never released; only an interruption stays an error.
func custodyFact(ctx context.Context, td *taskdir.TaskDir) (retention.Observation, error) {
	pending, err := custody.ObserveReleasePending(ctx, td)
	if err == nil {
		return observed(pending), nil
	}
	if Interrupted(ctx, err) {
		return retention.ObservationUnknown, err
	}
	return retention.ObservationUnavailable, nil
}

func (g guard) scheduleFact(ctx context.Context, id string) (retention.Schedule, error) {
	switch g.schedule.State() {
	case Absent:
		return retention.ScheduleNone, nil
	case Observed:
	default:
		return retention.ScheduleUnavailable, nil
	}
	occurrence, err := g.schedule.reader.GetOccurrence(ctx, id)
	if task.RecordAbsent(err) {
		return retention.ScheduleNone, nil
	}
	if err != nil {
		if Interrupted(ctx, err) {
			return retention.ScheduleUnknown, err
		}
		return retention.ScheduleUnavailable, nil
	}
	return occurrenceSchedule(occurrence), nil
}

// occurrenceSchedule accepts only a released occurrence whose cached result is
// final. Active, unknown and closed-without-outcome occurrences stay pinned.
func occurrenceSchedule(occurrence scheduleoccurrence.Occurrence) retention.Schedule {
	if occurrence.Release == nil || occurrence.Result == nil {
		return retention.ScheduleUnresolved
	}
	switch occurrence.Result.Verdict {
	case "committed", "rejected", "not_created":
		return retention.ScheduleReleasedFinal
	}
	return retention.ScheduleUnresolved
}

func observed(present bool) retention.Observation {
	if present {
		return retention.ObservationPresent
	}
	return retention.ObservationAbsent
}

// Interrupted applies the shared rule: only a pure context interruption
// of this invocation is an interruption; any concrete cause stays a fault.
func Interrupted(ctx context.Context, err error) bool {
	return ctx.Err() != nil && !taskdir.CleanupFault(err) && prooferr.ContextInterruptionOnly(err)
}
