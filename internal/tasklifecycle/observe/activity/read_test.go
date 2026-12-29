package activity

import (
	"context"
	"errors"
	"slices"
	"testing"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/startedrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/outputactivity"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

const lastOutput = "2026-01-02T03:04:05Z"

type readerFake struct {
	evidence                                      taskfacts.TaskEvidence
	interaction                                   *taskinteraction.InteractionState
	released                                      bool
	evidenceErr, leaseErr, questionErr, outputErr error
	calls                                         []string
}

func (r *readerFake) ReportTaskEvidence(context.Context, string) (taskfacts.TaskEvidence, error) {
	r.calls = append(r.calls, "evidence")
	return r.evidence, r.evidenceErr
}

func (r *readerFake) ReadNeverStartedTaskContext(context.Context, string) (bool, string, error) {
	r.calls = append(r.calls, "never-started")
	return false, "", nil
}

func (r *readerFake) ReadLaunchedTaskRunnerReleased(context.Context, string) (bool, error) {
	r.calls = append(r.calls, "lease")
	return r.released, r.leaseErr
}

func (r *readerFake) ReadTaskInteractionState(context.Context, string) (*taskinteraction.InteractionState, error) {
	r.calls = append(r.calls, "interaction")
	return r.interaction, r.questionErr
}

func (r *readerFake) ReadTaskOutputActivity(context.Context, string) (*outputactivity.OutputActivity, error) {
	r.calls = append(r.calls, "output")
	return &outputactivity.OutputActivity{LastProviderOutputAt: lastOutput}, r.outputErr
}

func workingTask() *readerFake {
	return &readerFake{evidence: taskfacts.TaskEvidence{Exists: true, Started: &startedrecord.ProviderStartedRecord{}, Inspection: &taskfacts.TaskInspection{StartExists: true}}}
}

func TestReadTakesTheRunnerLeaseBeforeTheRecords(t *testing.T) {
	reader := workingTask()
	observed, err := Read(t.Context(), reader, "task")
	if err != nil || observed.State != (State{Name: Working}) {
		t.Fatalf("running task: %+v %v", observed.State, err)
	}
	if want := []string{"lease", "evidence", "interaction"}; !slices.Equal(reader.calls, want) {
		t.Fatalf("reads ran as %v, want %v", reader.calls, want)
	}
}

func TestReadTurnsAnyFailedReadIntoUnknownWithItsCause(t *testing.T) {
	broken := errors.New("damaged record")
	unknown := State{Name: Unknown, Reason: RecordsUnreadable, LastOutputAt: lastOutput}
	for name, test := range map[string]struct {
		fail      func(*readerFake)
		returned  bool
		wantState State
	}{
		"evidence":    {func(r *readerFake) { r.evidenceErr = broken }, true, unknown},
		"lease":       {func(r *readerFake) { r.leaseErr = broken }, false, unknown},
		"interaction": {func(r *readerFake) { r.questionErr = broken }, false, unknown},
		"output": {
			func(r *readerFake) { r.released, r.outputErr = true, broken }, false,
			State{Name: Unknown, Reason: RunnerGone, LastOutputAt: lastOutput},
		},
		"evidence after a proven end": {func(r *readerFake) {
			r.evidenceErr, r.evidence.Inspection.Outcome = broken, &taskoutcome.OutcomeRecord{}
		}, true, State{Name: Ended}},
	} {
		t.Run(name, func(t *testing.T) {
			reader := workingTask()
			test.fail(reader)
			observed, err := Read(t.Context(), reader, "task")
			if observed.State != test.wantState {
				t.Fatalf("got %+v, want %+v", observed.State, test.wantState)
			}
			if errors.Is(err, broken) != test.returned || errors.Is(observed.Fault, broken) == test.returned {
				t.Fatalf("cause is lost or in the wrong place: returned=%v fault=%v", err, observed.Fault)
			}
		})
	}
}

func TestReadGivesAMissingTaskNoState(t *testing.T) {
	missing := errors.New("task is gone")
	observed, err := Read(t.Context(), &readerFake{evidenceErr: missing}, "task")
	if !errors.Is(err, missing) || observed.State != (State{}) {
		t.Fatalf("missing task: %+v %v", observed.State, err)
	}
}
