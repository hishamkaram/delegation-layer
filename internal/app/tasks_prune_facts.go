package app

import (
	"context"
	"errors"
	"io/fs"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/retention"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/supervisor"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/workspace"
)

// Observation states reported for an owner read once per batch or run.
const (
	pruneOwnerObserved    = "observed"
	pruneOwnerAbsent      = "absent"
	pruneOwnerUnavailable = "unavailable"
)

// pruneQueue is one complete snapshot of the root's private supervisor
// queue. Only an observed snapshot can prove that a task has no row.
type pruneQueue struct {
	observed bool
	rows     map[string]bool
}

// pruneQueueFromJobs indexes ordinary task rows by task ID. A managed label
// that is not a canonical task identity invalidates the whole snapshot, so it
// can never prove a row absent.
func pruneQueueFromJobs(rootID string, jobs []pueue.Job) pruneQueue {
	rows := make(map[string]bool, len(jobs))
	for _, job := range jobs {
		if job.Label == nil {
			continue
		}
		id, managed, inspectionWorker, err := supervisor.LegacyJobTaskID(*job.Label, rootID)
		if err != nil {
			return pruneQueue{}
		}
		if managed && !inspectionWorker {
			rows[id] = true
		}
	}
	return pruneQueue{observed: true, rows: rows}
}

func (q pruneQueue) state() string {
	if q.observed {
		return pruneOwnerObserved
	}
	return pruneOwnerUnavailable
}

// pruneOccurrences is the scheduler store's read port. A nil reader means the
// store state is fixed for the run by state.
type pruneOccurrences interface {
	GetOccurrence(ctx context.Context, taskID string) (contract.Occurrence, error)
}

type pruneSchedule struct {
	reader pruneOccurrences
	state  string
}

// pruneFactGuard gathers the external retirement facts from their owners.
// The task store calls it while it holds the task's exclusions, so it takes no
// task or maintenance lock: it reads through a separate lock-free task handle.
type pruneFactGuard struct {
	store    *taskdir.Store
	queue    pruneQueue
	schedule pruneSchedule
}

var _ taskdir.RetirementGuard = pruneFactGuard{}

func (g pruneFactGuard) TaskRetirementFactsContext(ctx context.Context, id string) (facts retention.ExternalFacts, resultErr error) {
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
	if facts.CustodyReleasePending, err = pruneCustody(ctx, td); err != nil {
		return facts, err
	}
	if facts.Schedule, err = g.scheduleFact(ctx, id); err != nil {
		return facts, err
	}
	registered, err := workspace.TaskRegistrationPresent(ctx, g.store, id)
	if err != nil {
		return facts, err
	}
	facts.WorkspaceRegistration = pruneObserved(registered)
	return facts, nil
}

// queueRow proves absence only for a task bound to this root's private
// supervisor, whose rows all live in the snapshotted queue.
func (g pruneFactGuard) queueRow(id string, meta *task.MetaRecord) retention.Observation {
	if !g.queue.observed || !pueue.IsPrivateConfig(g.store.Root, meta.SupervisorConfig.ConfigPath) {
		return retention.ObservationUnavailable
	}
	return pruneObserved(g.queue.rows[id])
}

// pruneCustody reports remaining legacy custody work. A pool that cannot be
// read is unavailable, never released; only an interruption stays an error.
func pruneCustody(ctx context.Context, td *taskdir.TaskDir) (retention.Observation, error) {
	pending, err := closedLifetimeCustodyReleasePending(ctx, td)
	if err == nil {
		return pruneObserved(pending), nil
	}
	if pruneInterrupted(ctx, err) {
		return retention.ObservationUnknown, err
	}
	return retention.ObservationUnavailable, nil
}

func (g pruneFactGuard) scheduleFact(ctx context.Context, id string) (retention.Schedule, error) {
	switch g.schedule.state {
	case pruneOwnerAbsent:
		return retention.ScheduleNone, nil
	case pruneOwnerObserved:
	default:
		return retention.ScheduleUnavailable, nil
	}
	occurrence, err := g.schedule.reader.GetOccurrence(ctx, id)
	if errors.Is(err, fs.ErrNotExist) {
		return retention.ScheduleNone, nil
	}
	if err != nil {
		if pruneInterrupted(ctx, err) {
			return retention.ScheduleUnknown, err
		}
		return retention.ScheduleUnavailable, nil
	}
	return occurrenceSchedule(occurrence), nil
}

// occurrenceSchedule accepts only a released occurrence whose cached result is
// final. Active, unknown and closed-without-outcome occurrences stay pinned.
func occurrenceSchedule(occurrence contract.Occurrence) retention.Schedule {
	if occurrence.Release == nil || occurrence.Result == nil {
		return retention.ScheduleUnresolved
	}
	switch occurrence.Result.Verdict {
	case "committed", "rejected", "not_created":
		return retention.ScheduleReleasedFinal
	}
	return retention.ScheduleUnresolved
}

func pruneObserved(present bool) retention.Observation {
	if present {
		return retention.ObservationPresent
	}
	return retention.ObservationAbsent
}

// pruneInterrupted applies the shared rule: only a pure context interruption
// of this invocation is an interruption; any concrete cause stays a fault.
func pruneInterrupted(ctx context.Context, err error) bool {
	return ctx.Err() != nil && task.ContextInterruptionOnly(err)
}
