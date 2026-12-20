package watch

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskids"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

type waitEvidenceFake struct {
	read func(context.Context, string) (taskfacts.TaskEvidence, error)
}

func (f waitEvidenceFake) ReadTaskEvidence(ctx context.Context, id string) (taskfacts.TaskEvidence, error) {
	return f.read(ctx, id)
}

func (waitEvidenceFake) ReadNeverStartedTaskContext(context.Context, string) (bool, string, error) {
	return false, "", nil
}

func waitPendingFacts(id string) taskfacts.TaskEvidence {
	return taskfacts.TaskEvidence{TaskID: id, Exists: true, Inspection: &taskfacts.TaskInspection{Publication: task.PublicationUnknown}}
}

func waitPublishedFacts(id string, rejected bool) taskfacts.TaskEvidence {
	facts := waitPendingFacts(id)
	facts.Inspection.Publication = task.PublicationCommitted
	if rejected {
		facts.Inspection.Publication = task.PublicationRejected
	}
	facts.Inspection.Outcome = &taskoutcome.OutcomeRecord{}
	return facts
}

func TestWaitAnyReportsAllReadyTasksInInputOrder(t *testing.T) {
	reader := waitEvidenceFake{read: func(_ context.Context, id string) (taskfacts.TaskEvidence, error) {
		if id == taskids.First {
			return waitPendingFacts(id), nil
		}
		return waitPublishedFacts(id, id == taskids.Third), nil
	}}
	result := commandcapture.Of(Run(t.Context(), commandinput.Values{WaitOptions: commandinput.WaitOptions{WaitTaskIDs: []string{taskids.First, taskids.Third, taskids.Second}}}, reader, controlresponse.New("wait"), time.Second))
	if result.Code != 0 || result.Response.Wait == nil || !result.Response.Wait.Satisfied {
		t.Fatalf("any wait did not complete: %+v", result)
	}
	tasks := result.Response.Wait.Tasks
	if len(tasks) != 3 || tasks[0].Ready || tasks[1].TaskID != taskids.Third || !tasks[1].Ready || (tasks[1].Failure == nil || tasks[1].Failure.Code != "provider_output_rejected") || tasks[2].TaskID != taskids.Second || !tasks[2].Ready {
		t.Fatalf("any wait dropped, reordered, or misclassified tasks: %+v", tasks)
	}
}

func TestWaitAllNeedsEveryTaskAndObservesChanges(t *testing.T) {
	reads := map[string]int{}
	reader := waitEvidenceFake{read: func(_ context.Context, id string) (taskfacts.TaskEvidence, error) {
		reads[id]++
		if id == taskids.Second && reads[id] == 1 {
			return waitPendingFacts(id), nil
		}
		return waitPublishedFacts(id, false), nil
	}}
	result := commandcapture.Of(Run(t.Context(), commandinput.Values{WaitOptions: commandinput.WaitOptions{WaitAll: true, WaitTaskIDs: []string{taskids.First, taskids.Second}}, Watch: time.Second}, reader, controlresponse.New("wait"), time.Nanosecond))
	if result.Code != 0 || !result.Response.Wait.Satisfied || reads[taskids.Second] < 2 || len(result.Response.Wait.Tasks) != 2 {
		t.Fatalf("all wait completed before every task: %+v, reads=%v", result, reads)
	}
}

func TestWaitMissingOrFaultDoesNotHideBehindReadyTask(t *testing.T) {
	fault := errors.New("injected evidence corruption")
	for _, test := range []struct {
		name string
		err  error
		code string
	}{{"missing", nil, "task_not_found"}, {"fault", fault, "task_observation_failed"}} {
		t.Run(test.name, func(t *testing.T) {
			reader := waitEvidenceFake{read: func(_ context.Context, id string) (taskfacts.TaskEvidence, error) {
				if id == taskids.First {
					return waitPublishedFacts(id, false), nil
				}
				return taskfacts.TaskEvidence{TaskID: id}, test.err
			}}
			result := commandcapture.Of(Run(t.Context(), commandinput.Values{WaitOptions: commandinput.WaitOptions{WaitTaskIDs: []string{taskids.First, taskids.Second}}}, reader, controlresponse.New("wait"), time.Second))
			if result.Code != 1 || result.Response.Failure == nil || result.Response.Failure.Code != test.code {
				t.Fatalf("ready task hid %s: %+v", test.name, result)
			}
		})
	}
}

func TestWaitUndeterminedExpiresWithoutTreatingSealAsClosure(t *testing.T) {
	reader := waitEvidenceFake{read: func(_ context.Context, id string) (taskfacts.TaskEvidence, error) {
		facts := waitPendingFacts(id)
		facts.Inspection.Publication = task.PublicationPending
		facts.Seal = &exitrecord.ProviderExitRecord{}
		return facts, nil
	}}
	for _, watch := range []time.Duration{0, time.Millisecond} {
		result := commandcapture.Of(Run(t.Context(), commandinput.Values{Watch: watch, WaitOptions: commandinput.WaitOptions{WaitTaskIDs: []string{taskids.First}}}, reader, controlresponse.New("wait"), time.Second))
		if result.Code != 3 || result.Response.Wait.Satisfied || len(result.Response.Wait.Tasks) != 1 || result.Response.Wait.Tasks[0].Ready {
			t.Fatalf("undetermined turn became ready for watch %s: %+v", watch, result)
		}
	}
}

func TestWaitWatchDeadlineBoundsTheRead(t *testing.T) {
	reader := waitEvidenceFake{read: func(ctx context.Context, id string) (taskfacts.TaskEvidence, error) {
		<-ctx.Done()
		return taskfacts.TaskEvidence{TaskID: id}, ctx.Err()
	}}
	result := commandcapture.Of(Run(t.Context(), commandinput.Values{Watch: time.Millisecond, WaitOptions: commandinput.WaitOptions{WaitTaskIDs: []string{taskids.First}}}, reader, controlresponse.New("wait"), time.Second))
	if result.Code != 3 || result.Response.Failure != nil {
		t.Fatalf("deadline became an operational fault: %+v", result)
	}
}

func TestWaitDoesNotMistakeAnEvidenceDeadlineForWatchExpiry(t *testing.T) {
	reader := waitEvidenceFake{read: func(context.Context, string) (taskfacts.TaskEvidence, error) {
		return taskfacts.TaskEvidence{}, context.DeadlineExceeded
	}}
	result := commandcapture.Of(Run(t.Context(), commandinput.Values{Watch: time.Hour, WaitOptions: commandinput.WaitOptions{WaitTaskIDs: []string{taskids.First}}}, reader, controlresponse.New("wait"), time.Second))
	if result.Code != 1 || result.Response.Failure == nil || result.Response.Failure.Code != "task_observation_failed" || !errors.Is(result.Err, context.DeadlineExceeded) {
		t.Fatalf("evidence fault became watch expiry: %+v", result)
	}
}

func TestWaitRedactsEvidenceDiagnosticsAndPreservesCause(t *testing.T) {
	secret := errors.New("provider error containing private output")
	reader := waitEvidenceFake{read: func(context.Context, string) (taskfacts.TaskEvidence, error) {
		return taskfacts.TaskEvidence{}, secret
	}}
	result := commandcapture.Of(Run(t.Context(), commandinput.Values{WaitOptions: commandinput.WaitOptions{WaitTaskIDs: []string{taskids.First}}}, reader, controlresponse.New("wait"), time.Second))
	if result.Code != 1 || !errors.Is(result.Err, secret) || strings.Contains(result.Response.Error, secret.Error()) || result.Response.TaskID != taskids.First {
		t.Fatalf("evidence failure lost safe typed context: %+v", result)
	}
}

func TestWaitDeadlineDoesNotHideConcreteEvidenceFault(t *testing.T) {
	reader := waitEvidenceFake{read: func(ctx context.Context, id string) (taskfacts.TaskEvidence, error) {
		<-ctx.Done()
		return taskfacts.TaskEvidence{TaskID: id}, errors.Join(ctx.Err(), task.ErrEvidenceFault)
	}}
	result := commandcapture.Of(Run(t.Context(), commandinput.Values{Watch: time.Millisecond, WaitOptions: commandinput.WaitOptions{WaitTaskIDs: []string{taskids.First}}}, reader, controlresponse.New("wait"), time.Second))
	if result.Code != 1 || result.Response.Failure == nil || result.Response.Failure.Code != "task_observation_failed" || !errors.Is(result.Err, task.ErrEvidenceFault) {
		t.Fatalf("deadline hid concrete evidence fault: %+v", result)
	}
}
