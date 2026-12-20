package stream

import (
	"bytes"
	"strings"
	"testing"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clidentity "github.com/hishamkaram/delegation-layer/internal/provider/claude/identity"
	clevidence "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/evidencefixture"
	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
	clstreamfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/streamfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

func TestStreamInterpreterRetainsCallerIdentity(t *testing.T) {
	ref := clcontract.Reference()
	ref.Adapter, ref.Version, ref.SHA256 = "ccr:print", "test-v1", strings.Repeat("a", 64)
	interpreter, err := NewStreamInterpreter(ref)
	if err != nil {
		t.Fatal(err)
	}
	session, err := clidentity.FreshSessionID(clsessionfixture.RootID, clsessionfixture.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(session), resultLine(session, "answer"))
	input := claudeInput(stdout)
	input.Seal.Predicate = ref
	input.RecordedSession = &tasksession.SessionIdentity{Provider: "ccr:print", ConversationID: session}
	var answer bytes.Buffer
	result, err := interpreter.Evaluate(input, &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || result.Verdict != task.VerdictCommitted || result.Session == nil || result.Session.Provider != "ccr:print" {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	input.RecordedSession.Provider = clcontract.Provider
	answer.Reset()
	result, err = interpreter.Evaluate(input, &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != refusalIdentity || answer.Len() != 0 {
		t.Fatalf("cross-provider identity accepted: %+v %v", result, err)
	}
	input.RecordedSession.Provider = "ccr:print"
	input.Seal.ExitCode = 1
	result, err = interpreter.Evaluate(input, &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || result.Verdict != task.VerdictRejected {
		t.Fatalf("outer failure accepted: %+v %v", result, err)
	}
}

func TestStreamObserverRecordsCallerIdentityAcrossChunks(t *testing.T) {
	session, err := clidentity.FreshSessionID(clsessionfixture.RootID, clsessionfixture.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	var recorded tasksession.SessionIdentity
	observer, err := clidentity.NewStreamIdentityObserver("ccr:print", clsessionfixture.RootID, clsessionfixture.TaskID, tasksession.SessionExpectation{}, func(identity tasksession.SessionIdentity) error { recorded = identity; return nil })
	if err != nil {
		t.Fatal(err)
	}
	data := []byte(clstreamfixture.InitLine(session) + "\n")
	for _, value := range data {
		observer.Observe([]byte{value})
	}
	if err := observer.Complete(); err != nil {
		t.Fatal(err)
	}
	if recorded.Provider != "ccr:print" || recorded.ConversationID != session {
		t.Fatalf("identity=%+v", recorded)
	}
}
