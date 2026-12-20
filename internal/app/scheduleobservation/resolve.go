package scheduleobservation

import (
	"context"
	"errors"
	"time"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	schedulerruntime "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime"
	taskcollection "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collection"
	tasktaskstatus "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskstatus"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"

	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectionwait"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/supervisorwait"
)

// Observer decides whether a scheduled occurrence can be released. It asks
// for collection options only after proven closure with pending publication.
type Observer struct {
	Root              string
	CollectionOptions func() taskcollection.CollectionOptions
}

func (observer Observer) Resolve(td *taskdir.TaskDir, observed tasktaskstatus.StatusResult, statusErr error) (schedulerruntime.TaskState, error) {
	observation, err := observationFromStatus(td, observed)
	if err != nil {
		return schedulerruntime.TaskState{}, errors.Join(statusErr, err)
	}
	state := schedulerruntime.TaskState{Observation: observation}
	if statusErr != nil {
		if !observed.ControlObservation || !supervisorwait.UncertainOnly(statusErr) {
			return schedulerruntime.TaskState{}, statusErr
		}
		// A missing queue row is not closure. Only the existing permanent
		// refusal plus complete never-launched proof can resolve this case.
		state, err = observeNeverStarted(td, observed, state, false)
		if err == nil && state.Release != nil {
			err = proveObservedWinner(td, state.Observation)
		}
		if err != nil || state.Release == nil {
			return schedulerruntime.TaskState{}, errors.Join(statusErr, err)
		}
		state.Observation.FaultCode = "supervisor_unknown"
		return state, statusErr
	}
	// Every branch below records this observation, including a pending
	// closure without release, so an existing winner is proven first.
	if err = proveObservedWinner(td, state.Observation); err != nil {
		return schedulerruntime.TaskState{}, err
	}
	durable, err := guardianclosure.ReadDurableClosureProof(context.Background(), td)
	if err == nil {
		proof, proofErr := durable.Proof()
		if proofErr != nil {
			return schedulerruntime.TaskState{}, proofErr
		}
		ref := proof.TerminationSHA256()
		if ref == "" {
			ref = proof.WorkerWaitSHA256()
		}
		state.Release = &scheduleoccurrence.Release{ReleasedAt: time.Now().UTC(), Kind: scheduleoccurrence.ReleaseClosed, Ref: ref}
		return observer.collectAtClosure(td, observed, state)
	}
	if !errors.Is(err, guardianclosure.ErrProofPending) {
		return schedulerruntime.TaskState{}, err
	}
	return observeNeverStarted(td, observed, state, true)
}

// Collect owns recovery from the existing seal. Native closure has already
// been validated; a diagnostic from Collect cannot invalidate that proof when
// the subsequent local evidence read succeeds.
func (observer Observer) collectAtClosure(td *taskdir.TaskDir, observed tasktaskstatus.StatusResult, state schedulerruntime.TaskState) (schedulerruntime.TaskState, error) {
	if state.Observation.Publication != task.PublicationPending {
		// Resolve already proved an existing winner.
		return state, nil
	}
	options := observer.CollectionOptions()
	options.ObserveSupervisor = false
	collected, collectErr := taskcollection.Collect(observer.Root, td, options)
	// A publication this pass could not prove is not recovered from a fallback
	// inspection in the same pass; a later observation records it.
	if errors.Is(collectErr, prooferr.ErrUncertainDurability) {
		return schedulerruntime.TaskState{}, collectErr
	}
	// The occurrence result and its quota are projected from these records.
	inspection, err := td.InspectDurableContext(context.Background())
	if err != nil {
		// The reporting collector may have seen the same late winner.
		// Withhold its disputed verdict if this inspection could not prove it.
		return schedulerruntime.TaskState{}, prooferr.JoinOutcome(collectErr, err)
	}
	observed.Inspection = inspection
	state.Observation, err = observationFromStatus(td, observed)
	if err != nil {
		return schedulerruntime.TaskState{}, errors.Join(collectErr, err)
	}
	switch {
	case collectErr != nil && !collectionwait.PendingOnly(collectErr):
		state.Observation.FaultCode = "collection_failed"
	case collectErr != nil || collected.Waiting || collected.Pending != "":
		state.Observation.FaultCode = "collection_pending"
	}
	return state, collectErr
}

// An existing winner is recorded as the occurrence's result, so the task
// directory it was read from is proven durable before any state carries it.
func proveObservedWinner(td *taskdir.TaskDir, observation scheduleoccurrence.Observation) error {
	if observation.Publication == task.PublicationUnknown || observation.Publication == task.PublicationPending {
		return nil
	}
	_, err := td.InspectDurableContext(context.Background())
	return err
}

func observationFromStatus(td *taskdir.TaskDir, observed tasktaskstatus.StatusResult) (scheduleoccurrence.Observation, error) {
	observation := scheduleoccurrence.Observation{
		ObservedAt: time.Now().UTC(), Admission: observed.Admission, Liveness: observed.Liveness,
	}
	if observed.Inspection == nil {
		return observation, nil
	}
	observation.Publication = observed.Inspection.Publication
	if observed.Inspection.Outcome == nil {
		return observation, nil
	}
	ref, err := td.OutcomeReference()
	if err != nil {
		observation.Publication = task.PublicationUnknown
		return observation, err
	}
	observation.OutcomeSHA256 = ref
	return observation, nil
}

func observeNeverStarted(td *taskdir.TaskDir, observed tasktaskstatus.StatusResult, state schedulerruntime.TaskState, allowFence bool) (schedulerruntime.TaskState, error) {
	if observed.Pending != "" {
		return state, nil
	}
	var proven bool
	var ref string
	var err error
	if allowFence && observed.AdmissionObserved && observed.Admission == task.AdmissionNotAdmitted {
		proven, ref, err = td.FenceUnlaunchedTaskContext(context.Background())
	} else {
		proven, ref, err = td.ProveUnlaunchedTaskReferenceContext(context.Background())
	}
	if err != nil {
		return schedulerruntime.TaskState{}, err
	}
	if proven {
		state.Release = &scheduleoccurrence.Release{ReleasedAt: time.Now().UTC(), Kind: scheduleoccurrence.ReleaseClosed, Ref: ref}
	}
	return state, nil
}
