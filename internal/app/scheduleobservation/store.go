package scheduleobservation

import (
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskstatus"

	"github.com/hishamkaram/delegation-layer/internal/app/storecustody"

	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	schedulerruntime "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Observe owns the task directory for this pass, including any collection
// and release proof. The caller retains the store's cleanup decision.
func (observer Observer) Observe(store *taskdir.Store, id string, status func(*taskdir.Store, *taskdir.TaskDir) (taskstatus.StatusResult, error)) (state schedulerruntime.TaskState, resultErr error) {
	exists, err := store.TaskEntryExists(id)
	if err != nil {
		return state, err
	}
	if !exists {
		state.Observation = scheduleoccurrence.Observation{ObservedAt: time.Now().UTC()}
		state.Observation.Admission = task.AdmissionNotAdmitted
		state.Release = &scheduleoccurrence.Release{ReleasedAt: time.Now().UTC(), Kind: scheduleoccurrence.ReleaseNotCreated, Ref: "task_absent"}
		return state, nil
	}
	td, err := store.OpenTask(id)
	if err != nil {
		// Missing locks in an existing directory are partial evidence.
		return state, err
	}
	defer func() { clearSchedulerStateOnCloseFault(&state, &resultErr, td.Close()) }()
	observed, err := status(store, td)
	return observer.Resolve(td, observed, err)
}

func CloseStore(state *schedulerruntime.TaskState, resultErr *error, store *taskdir.Store) {
	if !storecustody.Retained(*resultErr, store) {
		clearSchedulerStateOnCloseFault(state, resultErr, store.Close())
	}
}

// Local read/close faults discard this pass; task diagnostics accompanying a
// fully validated observation and release do not erase those independent facts.
func clearSchedulerStateOnCloseFault(state *schedulerruntime.TaskState, resultErr *error, closeErr error) {
	if closeErr != nil {
		*state = schedulerruntime.TaskState{}
		*resultErr = errors.Join(*resultErr, closeErr)
	}
}
