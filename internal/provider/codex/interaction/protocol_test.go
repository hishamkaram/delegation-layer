package interaction

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxfixture "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/evidencefixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// initializedAppServer drives the whole-line path, which only interactive-v1
// uses.
func initializedAppServer(t *testing.T) *appServerProtocol {
	t.Helper()
	request := taskspec.TaskRecord{Mode: cxcontract.Mode, CanonicalCwd: "/workspace", RequestedConfig: taskrequest.TaskConfig{Model: "requested-model", Effort: "max"}}
	protocol, err := NewProtocol(request, tasksession.SessionExpectation{}, nil, Historical, func(reported string) bool { return reported == request.CanonicalCwd })
	if err != nil {
		t.Fatal(err)
	}
	p, ok := protocol.(*appServerProtocol)
	if !ok {
		t.Fatal("wrong protocol")
	}
	if _, err = p.Start([]byte("literal brief")); err != nil {
		t.Fatal(err)
	}
	for _, line := range appServerSetup() {
		if _, err = p.Receive([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func appServerSetup() []string {
	return []string{
		`{"id":"delegate-init","result":{}}`,
		fmt.Sprintf(`{"id":"delegate-thread","result":{"thread":{"id":%q},"cwd":"/workspace"}}`, cxfixture.ThreadID),
		`{"id":"delegate-turn","result":{"turn":{"id":"turn-1"}}}`,
	}
}

func receiveAppServer(t *testing.T, p *appServerProtocol, line string) exectransport.InteractionUpdate {
	t.Helper()
	update, err := p.Receive([]byte(line))
	if err != nil {
		t.Fatal(err)
	}
	return update
}

func TestAppServerClarificationPreservesNativeIDAndDoesNotInventAcknowledgement(t *testing.T) {
	p := initializedAppServer(t)
	update := receiveAppServer(t, p, fmt.Sprintf(`{"id":19,"method":"item/tool/requestUserInput","params":{"threadId":%q,"turnId":"turn-1","isBlocking":true,"questions":[{"id":"color","question":"Choose a color","isOther":true,"options":[{"label":"Blue"}]}]}}`, cxfixture.ThreadID))
	if len(update.Events) != 1 || update.Events[0].Request == nil {
		t.Fatal("missing request")
	}
	request := update.Events[0].Request
	frame, err := p.Encode(taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "reply", TurnID: "turn-1", RequestID: request.ID, Answers: map[string][]string{"color": {"Blue"}}})
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		ID     int `json:"id"`
		Result struct {
			Answers map[string]struct {
				Answers []string `json:"answers"`
			} `json:"answers"`
		} `json:"result"`
	}
	if err = json.Unmarshal(frame, &response); err != nil {
		t.Fatal(err)
	}
	if response.ID != 19 || len(response.Result.Answers["color"].Answers) != 1 || response.Result.Answers["color"].Answers[0] != "Blue" {
		t.Fatalf("invalid native response: %s", frame)
	}
	update = receiveAppServer(t, p, fmt.Sprintf(`{"method":"serverRequest/resolved","params":{"threadId":%q,"requestId":19}}`, cxfixture.ThreadID))
	if len(update.Events) != 1 || update.Events[0].Kind != "resolved" {
		t.Fatalf("resolution invented delivery acknowledgement: %+v", update)
	}
}

func TestAppServerSteeringBindsActiveTurnAndAcknowledgesNativeResponse(t *testing.T) {
	p := initializedAppServer(t)
	id := strings.Repeat("b", 32)
	frame, err := p.Encode(taskinteraction.InteractionMessage{ID: id, Kind: "steer", TurnID: "turn-1", Text: "Focus on latency"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(frame, []byte(`"expectedTurnId":"turn-1"`)) || !bytes.Contains(frame, []byte(`"method":"turn/steer"`)) {
		t.Fatalf("missing active-turn precondition: %s", frame)
	}
	update := receiveAppServer(t, p, fmt.Sprintf(`{"id":"delegate-steer-%s","result":{"turnId":"turn-1"}}`, id))
	if len(update.Events) != 1 || update.Events[0].Delivery.State != "acknowledged" {
		t.Fatalf("native response lost: %+v", update)
	}
	if _, err = p.Encode(taskinteraction.InteractionMessage{ID: id, Kind: "steer", TurnID: "old-turn", Text: "late"}); err == nil {
		t.Fatal("stale steering accepted")
	}
}

func TestAppServerNeverApprovesNativeToolRequests(t *testing.T) {
	p := initializedAppServer(t)
	update := receiveAppServer(t, p, `{"id":5,"method":"item/commandExecution/requestApproval","params":{}}`)
	if len(update.Events) != 0 || len(update.Outbound) != 1 || !bytes.Contains(update.Outbound[0], []byte(`"error"`)) {
		t.Fatalf("tool permission exposed as clarification: %+v", update)
	}
}

func TestAppServerSealedResultRequiresRootCompletion(t *testing.T) {
	lines := appServerSetup()
	lines = append(lines, fmt.Sprintf(`{"method":"item/completed","params":{"threadId":%q,"turnId":"turn-1","item":{"type":"agentMessage","text":"answer","phase":"final_answer"}}}`, cxfixture.ThreadID))
	complete := fmt.Sprintf(`{"method":"turn/completed","params":{"threadId":%q,"turn":{"id":"turn-1","status":"completed"}}}`, cxfixture.ThreadID)
	for _, tc := range []struct {
		name  string
		extra []string
		want  string
	}{
		{"success", []string{complete}, task.VerdictCommitted},
		{"incomplete", nil, task.VerdictRejected},
		{"duplicate completion", []string{complete, complete}, task.VerdictRejected},
		{"fatal error before success", []string{fmt.Sprintf(`{"method":"error","params":{"threadId":%q,"turnId":"turn-1","willRetry":false,"error":{"message":"failed"}}}`, cxfixture.ThreadID), complete}, task.VerdictRejected},
		{"native transient retry", []string{fmt.Sprintf(`{"method":"error","params":{"threadId":%q,"turnId":"turn-1","willRetry":true,"error":{"message":"retrying"}}}`, cxfixture.ThreadID), complete}, task.VerdictCommitted},
		{"conflicting completion error", []string{strings.Replace(complete, `"status":"completed"`, `"status":"completed","error":{"message":"failed"}`, 1)}, task.VerdictRejected},
	} {
		for _, revision := range RecordCaptureRevisions {
			t.Run(tc.name+"/"+revision.Reference(cxcontract.Mode).Version, func(t *testing.T) {
				stdout := []byte(strings.Join(append(append([]string{}, lines...), tc.extra...), "\n") + "\n")
				seal := cxfixture.Seal(stdout, nil)
				seal.Predicate = revision.Reference(cxcontract.Mode)
				var answer bytes.Buffer
				result, err := (interactionInterpreter{mode: cxcontract.Mode, revision: revision}).Evaluate(predicate.Input{Seal: seal}, &cxfixture.Evidence{Stdout: stdout}, &answer)
				if err != nil || result.Verdict != tc.want {
					t.Fatalf("result=%+v err=%v", result, err)
				}
			})
		}
	}
}

func TestCurrentAppServerRecordPathStreamsLargeFinalAndIgnoresOpaqueToolData(t *testing.T) {
	largeTool := strings.Repeat("tool-output-", controlrecord.MaxControlRecordSize/len("tool-output-")+2048)
	largeFinal := strings.Repeat("final-answer-", 32*1024*1024/len("final-answer-")+3)
	largeFinal = largeFinal[:32*1024*1024+11]
	tool := fmt.Sprintf(`{"method":"item/completed","params":{"threadId":%q,"turnId":"turn-1","item":{"type":"webSearch","id":"a","id":"b","phase":"opaque-a","phase":"opaque-b","aggregatedOutput":%q}}}`, cxfixture.ThreadID, largeTool)
	final := fmt.Sprintf(`{"method":"item/completed","params":{"threadId":%q,"turnId":"turn-1","item":{"type":"agentMessage","phase":"final_answer","text":%q}}}`, cxfixture.ThreadID, largeFinal)
	complete := fmt.Sprintf(`{"method":"turn/completed","params":{"threadId":%q,"turn":{"id":"turn-1","status":"completed"}}}`, cxfixture.ThreadID)
	stdout := []byte(strings.Join(append(append(append([]string{}, appServerSetup()...), tool), final, complete), "\n") + "\n")
	seal := cxfixture.Seal(stdout, nil)
	seal.Predicate = CurrentReference(cxcontract.Mode)
	var answer bytes.Buffer
	result, err := (interactionInterpreter{mode: cxcontract.Mode, revision: Current}).Evaluate(predicate.Input{Seal: seal}, &cxfixture.Evidence{Stdout: stdout}, &answer)
	if err != nil || result.Verdict != task.VerdictCommitted || answer.Len() != len(largeFinal) || answer.String() != largeFinal {
		t.Fatalf("large app-server result=%+v answer=%d err=%v", result, answer.Len(), err)
	}
}

// RecordCaptureRevisions are the revisions that share the corrected
// record parser; interactive-v1 keeps its own whole-line path.
var RecordCaptureRevisions = []Revision{Strict, Tolerant, Current}

func TestStrictAppServerUnknownLifecycleCannotComplete(t *testing.T) {
	lines := appServerSetup()
	lines = append(lines,
		fmt.Sprintf(`{"method":"turn/future","params":{"threadId":%q,"state":"completed"}}`, cxfixture.ThreadID),
		fmt.Sprintf(`{"method":"item/completed","params":{"threadId":%q,"turnId":"turn-1","item":{"type":"agentMessage","phase":"final_answer","text":"answer"}}}`, cxfixture.ThreadID),
		fmt.Sprintf(`{"method":"turn/completed","params":{"threadId":%q,"turn":{"id":"turn-1","status":"completed"}}}`, cxfixture.ThreadID),
	)
	stdout := []byte(strings.Join(lines, "\n") + "\n")
	seal := cxfixture.Seal(stdout, nil)
	seal.Predicate = StrictReference(cxcontract.Mode)
	var answer bytes.Buffer
	result, err := (interactionInterpreter{mode: cxcontract.Mode, revision: Strict}).Evaluate(predicate.Input{Seal: seal}, &cxfixture.Evidence{Stdout: stdout}, &answer)
	if err != nil || result.Verdict != task.VerdictRejected || answer.Len() != 0 {
		t.Fatalf("unknown lifecycle result=%+v answer=%q err=%v", result, answer.String(), err)
	}
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].Code != "incomplete_output" {
		t.Fatalf("unknown lifecycle diagnostics=%+v", result.Diagnostics)
	}
}

func TestHistoricalInteractiveV1RemainsReplayableAndStrictRecoveryIsDeclared(t *testing.T) {
	lines := appServerSetup()
	lines = append(lines,
		fmt.Sprintf(`{"method":"item/completed","params":{"threadId":%q,"turnId":"turn-1","item":{"type":"agentMessage","phase":"final_answer","text":"answer"}}}`, cxfixture.ThreadID),
		fmt.Sprintf(`{"method":"turn/completed","params":{"threadId":%q,"turn":{"id":"turn-1","status":"completed"}}}`, cxfixture.ThreadID),
	)
	stdout := []byte(strings.Join(lines, "\n") + "\n")
	old := NewHistoricalInterpreter(cxcontract.Mode)
	seal := cxfixture.Seal(stdout, nil)
	seal.Predicate = old.Reference()
	var answer bytes.Buffer
	result, err := old.Evaluate(predicate.Input{Seal: seal}, &cxfixture.Evidence{Stdout: stdout}, &answer)
	if err != nil || result.Verdict != task.VerdictCommitted || answer.String() != "answer" {
		t.Fatalf("historical interactive result=%+v answer=%q err=%v", result, answer.String(), err)
	}
	current, ok := NewStrictInterpreter(cxcontract.Mode).(interface {
		CanRecover(predicateref.PredicateRef) bool
		Recover(predicate.Input, predicate.Evidence, io.Writer) (taskinterpretation.Interpretation, error)
	})
	if !ok || !current.CanRecover(old.Reference()) {
		t.Fatal("interactive-v2 interpreter did not declare v1 recovery")
	}
	answer.Reset()
	result, err = current.Recover(predicate.Input{Seal: seal}, &cxfixture.Evidence{Stdout: stdout}, &answer)
	if err != nil || result.Verdict != task.VerdictCommitted || answer.String() != "answer" {
		t.Fatalf("recovered interactive result=%+v answer=%q err=%v", result, answer.String(), err)
	}
}

// ReplayFixture lets the external trace scenarios replay an exact revision
// without exposing the private interpreter or any live protocol state.
func ReplayFixture(revision Revision, mode string) predicate.Interpreter {
	return interactionInterpreter{mode: mode, revision: revision}
}
