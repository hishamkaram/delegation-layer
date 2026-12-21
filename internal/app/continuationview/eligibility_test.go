package continuationview_test

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/continuationview"
	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/config"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/resumption"
	tasksessionref "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
)

func TestTimeoutContinuationRequiresDurableTermination(t *testing.T) {
	request := &stoprecord.StopRequestRecord{Cause: "budget"}
	response := controlresponse.New("status")
	records := []taskfacts.StopRecord{{Request: request}}
	continuationview.Offer(&response, "/tmp/state", resumption.TimeoutContinuation(&taskspec.TaskRecord{TaskID: strings.Repeat("a", 32), Provider: "pi:json"}, records, nativecatalog.New(), "", "", "", nil, true, false))
	if response.Status != "" || response.Continuation != nil {
		t.Fatalf("unobserved budget stop was treated as timeout: %+v", response)
	}
	records[0].Observation = &stoprecord.StopObservedRecord{Terminated: true}
	continuationview.Offer(&response, "/tmp/state", resumption.TimeoutContinuation(&taskspec.TaskRecord{TaskID: strings.Repeat("a", 32), Provider: "pi:json"}, records, nativecatalog.New(), tasksessionref.ContinuationSessionObserved, "/usr/bin/delegate-run", "/usr/bin/delegate-run", nil, true, true))
	if response.Status != "timed_out" || response.Continuation == nil || !response.Continuation.Resumable {
		t.Fatalf("terminated budget stop was not resumable: %+v", response)
	}
}

func TestTimeoutContinuationWaitsForRunnerLeaseRelease(t *testing.T) {
	taskID := strings.Repeat("d", 32)
	records := []taskfacts.StopRecord{{Request: &stoprecord.StopRequestRecord{Cause: "budget"}, Observation: &stoprecord.StopObservedRecord{Terminated: true}}}
	request := &taskspec.TaskRecord{TaskID: taskID, Provider: "pi:json"}
	session := tasksessionref.ContinuationSessionObserved
	response := controlresponse.New("status")
	continuationview.Offer(&response, "/tmp/state", resumption.TimeoutContinuation(request, records, nativecatalog.New(), session, "/usr/bin/delegate-run", "/usr/bin/delegate-run", nil, false, true))
	if response.Status != "timed_out" || response.Continuation == nil || response.Continuation.Resumable || response.Continuation.ContinueCommand != "" {
		t.Fatalf("active runner lease was advertised as resumable: %+v", response.Continuation)
	}
	if response.Continuation.Reason != "runner lease is still active" {
		t.Fatalf("active runner lease reason=%q", response.Continuation.Reason)
	}
}

func TestTimeoutContinuationWithoutRecordedRunnerOmitsCommand(t *testing.T) {
	taskID := strings.Repeat("e", 32)
	records := []taskfacts.StopRecord{{Request: &stoprecord.StopRequestRecord{Cause: "budget"}, Observation: &stoprecord.StopObservedRecord{Terminated: true}}}
	response := controlresponse.New("status")
	continuationview.Offer(&response, "/tmp/state", resumption.TimeoutContinuation(&taskspec.TaskRecord{TaskID: taskID, Provider: "pi:json"}, records, nativecatalog.New(), tasksessionref.ContinuationSessionObserved, "", "", nil, true, true))
	if response.Continuation == nil || response.Continuation.Resumable || response.Continuation.ContinueCommand != "" {
		t.Fatalf("legacy task advertised an unusable continuation: %+v", response.Continuation)
	}
	if response.Continuation.Reason != "runner executable is unavailable for this task" {
		t.Fatalf("missing runner reason=%q", response.Continuation.Reason)
	}
}

func TestTimeoutContinuationWithoutRecordedEnvironmentOmitsCommand(t *testing.T) {
	taskID := strings.Repeat("f", 32)
	records := []taskfacts.StopRecord{{Request: &stoprecord.StopRequestRecord{Cause: "budget"}, Observation: &stoprecord.StopObservedRecord{Terminated: true}}}
	response := controlresponse.New("status")
	continuationview.Offer(&response, "/tmp/state", resumption.TimeoutContinuation(&taskspec.TaskRecord{TaskID: taskID, Provider: "pi:json"}, records, nativecatalog.New(), tasksessionref.ContinuationSessionObserved, "/usr/bin/delegate-run", "/usr/bin/delegate-run", nil, true, false))
	if response.Continuation == nil || response.Continuation.Resumable || response.Continuation.ContinueCommand != "" {
		t.Fatalf("legacy task advertised an unusable continuation: %+v", response.Continuation)
	}
	if response.Continuation.Reason != "launch environment is unavailable for this task" {
		t.Fatalf("missing environment reason=%q", response.Continuation.Reason)
	}
}

func TestNonresumableTimeoutOmitsContinuationCommand(t *testing.T) {
	taskID := strings.Repeat("c", 32)
	response := controlresponse.New("status")
	records := []taskfacts.StopRecord{{Request: &stoprecord.StopRequestRecord{Cause: "budget"}, Observation: &stoprecord.StopObservedRecord{Terminated: true}}}
	continuationview.Offer(&response, "/tmp/state", resumption.TimeoutContinuation(&taskspec.TaskRecord{TaskID: taskID, Provider: config.ProviderFixture}, records, nativecatalog.New(), tasksessionref.ContinuationSessionObserved, "", "", nil, true, false))
	if response.Continuation == nil || response.Continuation.Resumable || response.Continuation.ContinueCommand != "" {
		t.Fatalf("nonresumable timeout advertised a command: %+v", response.Continuation)
	}
}
