package interruptproof

import (
	"strings"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// Envelope checks the honest interruption contract: no
// outcome, payload, or publication promise, and exact continuation guidance.
func Envelope(t *testing.T, id string, response controlresponse.Envelope, source, nextAction string) {
	t.Helper()
	if response.Status != "interrupted" || response.Publication != task.PublicationUnknown.String() || response.Outcome != nil || response.Payload != nil || response.Pending != nil {
		t.Fatalf("%s interruption envelope = %+v", response.Command, response)
	}
	Continuation(t, id, response, source, nextAction == "continue_task")
	failure := response.Failure
	if failure == nil || failure.Code != "task_interrupted" || failure.Stage != response.Command || failure.NextAction != nextAction {
		t.Fatalf("%s failure = %+v, want task_interrupted/%s", response.Command, failure, nextAction)
	}
}

func Continuation(t *testing.T, id string, response controlresponse.Envelope, source string, resumable bool) {
	t.Helper()
	continuation := response.Continuation
	if continuation == nil || continuation.Resumable != resumable || continuation.PredecessorID != id || continuation.SessionSource != source || (continuation.ContinueCommand != "") != resumable {
		t.Fatalf("%s continuation = %+v, want resumable=%t source=%s", response.Command, continuation, resumable, source)
	}
	if resumable && !strings.Contains(continuation.ContinueCommand, "continue --task "+id) {
		t.Fatalf("%s continue command = %q", response.Command, continuation.ContinueCommand)
	}
}
