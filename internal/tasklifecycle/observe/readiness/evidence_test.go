package readiness

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/startedrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

func TestPassiveReadinessDoesNotTreatStopIntentOrSealAsClosure(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*taskfacts.TaskEvidence)
	}{
		{"undetermined", func(*taskfacts.TaskEvidence) {}},
		{"sealed", func(f *taskfacts.TaskEvidence) {
			f.Seal = &exitrecord.ProviderExitRecord{}
			f.Inspection.Publication = task.PublicationPending
		}},
		{"cancel-intent", func(f *taskfacts.TaskEvidence) {
			f.Stops = []taskfacts.StopRecord{{Request: &stoprecord.StopRequestRecord{Cause: "user"}}}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			facts := taskfacts.TaskEvidence{Exists: true, Inspection: &taskfacts.TaskInspection{}}
			test.edit(&facts)
			observed, err := ClassifyPassiveTaskEvidence(facts, "")
			if err != nil || observed.Ready || observed.Liveness != task.LivenessUndetermined || observed.Readiness != PassivePending {
				t.Fatalf("unproven task became ready: %+v, %v", observed, err)
			}
		})
	}
}

func TestPassivePublicationReadinessNeedsOutcome(t *testing.T) {
	facts := taskfacts.TaskEvidence{Exists: true, Inspection: &taskfacts.TaskInspection{Publication: task.PublicationCommitted}}
	if _, err := ClassifyPassiveTaskEvidence(facts, ""); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unbacked publication accepted: %v", err)
	}
	facts.Inspection.Outcome = &taskoutcome.OutcomeRecord{}
	observed, err := ClassifyPassiveTaskEvidence(facts, "")
	if err != nil || !observed.Ready || observed.Readiness != PassivePublished || observed.Liveness != task.LivenessUndetermined {
		t.Fatalf("committed outcome not ready with unknown liveness: %+v, %v", observed, err)
	}
}

func TestPassiveNeverStartedProofCannotOverrideExecution(t *testing.T) {
	facts := taskfacts.TaskEvidence{Exists: true, Started: &startedrecord.ProviderStartedRecord{}}
	if _, err := ClassifyPassiveTaskEvidence(facts, strings.Repeat("a", 64)); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("never-started reference overrode provider start: %v", err)
	}
}

type passiveReaderFake struct {
	facts taskfacts.TaskEvidence
	proof bool
	err   error
	calls int
}

func (r *passiveReaderFake) ReadTaskEvidence(context.Context, string) (taskfacts.TaskEvidence, error) {
	return r.facts, r.err
}

func (r *passiveReaderFake) ReadNeverStartedTaskContext(context.Context, string) (bool, string, error) {
	r.calls++
	if r.proof {
		return true, strings.Repeat("a", 64), nil
	}
	return false, "", nil
}

func TestPassiveLoaderUsesCompleteProofAndStopsAtReadFault(t *testing.T) {
	reader := &passiveReaderFake{facts: taskfacts.TaskEvidence{Exists: true, Stops: []taskfacts.StopRecord{{Request: &stoprecord.StopRequestRecord{Cause: stoprecord.StopCauseUser}}}}, proof: true}
	_, observed, err := ReadPassiveTaskObservation(t.Context(), reader, "11111111111111111111111111111111")
	if err != nil || !observed.Ready || observed.Readiness != PassiveNeverStarted || reader.calls != 1 {
		t.Fatalf("complete proof not used: %+v, %v calls=%d", observed, err, reader.calls)
	}
	// A task nobody refused cannot be proven, so its run lock is left alone.
	refused := reader.facts.Stops
	for _, stops := range [][]taskfacts.StopRecord{nil, {{Request: &stoprecord.StopRequestRecord{Cause: "budget"}}}} {
		reader.facts.Stops, reader.calls = stops, 0
		_, observed, err = ReadPassiveTaskObservation(t.Context(), reader, "11111111111111111111111111111111")
		if err != nil || observed.Readiness != PassivePending || reader.calls != 0 {
			t.Fatalf("unrefused task was probed: %+v, %v calls=%d", observed, err, reader.calls)
		}
	}
	reader.facts.Stops = refused
	reader.err, reader.calls = taskfault.ErrIdentityMismatch, 0
	_, _, err = ReadPassiveTaskObservation(t.Context(), reader, "11111111111111111111111111111111")
	if !errors.Is(err, taskfault.ErrIdentityMismatch) || reader.calls != 0 {
		t.Fatalf("read fault was retried or hidden: %v calls=%d", err, reader.calls)
	}
}
