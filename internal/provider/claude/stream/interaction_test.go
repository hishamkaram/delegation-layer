package stream

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clidentity "github.com/hishamkaram/delegation-layer/internal/provider/claude/identity"
	clevidence "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/evidencefixture"
	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
	clstreamfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/streamfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func initializedClaudeInteraction(t *testing.T) *claudeInteraction {
	t.Helper()
	req := taskspec.TaskRecord{RootID: clsessionfixture.RootID, TaskID: clsessionfixture.TaskID, Mode: clcontract.Mode}
	protocol, err := newClaudeInteraction(req, tasksession.SessionExpectation{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := protocol.(*claudeInteraction)
	if !ok {
		t.Fatal("wrong protocol")
	}
	if _, err = p.Start([]byte("ask one question")); err != nil {
		t.Fatal(err)
	}
	receiveClaudeInteraction(t, p, `{"type":"control_response","response":{"request_id":"delegate-initialize","subtype":"success","response":{}}}`)
	update := receiveClaudeInteraction(t, p, clstreamfixture.InitLine(p.expected))
	if len(update.Events) != 1 || update.Events[0].Kind != "ready" {
		t.Fatalf("no ready event: %+v", update)
	}
	return p
}

func receiveClaudeInteraction(t *testing.T, p *claudeInteraction, line string) exectransport.InteractionUpdate {
	t.Helper()
	update, err := p.Receive([]byte(line))
	if err != nil {
		t.Fatal(err)
	}
	return update
}

func TestClaudeInteractionAnswersOnlyQuestions(t *testing.T) {
	p := initializedClaudeInteraction(t)
	update := receiveClaudeInteraction(t, p, `{"type":"control_request","request_id":"native-question","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","tool_use_id":"tool-1","input":{"questions":[{"question":"Choose a color","header":"Color","multiSelect":true,"options":[{"label":"Blue"},{"label":"Red"}]}]}}}`)
	question := update.Events[0].Request
	if !question.Blocking || !question.Questions[0].Multiple || !question.Questions[0].FreeText {
		t.Fatalf("question lost semantics: %+v", question)
	}
	id := strings.Repeat("a", 32)
	frame, err := p.Encode(taskinteraction.InteractionMessage{ID: id, Kind: "reply", TurnID: p.turnID, RequestID: question.ID, Answers: map[string][]string{"1": {"Blue", "Red"}}})
	if err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Response struct {
			RequestID string `json:"request_id"`
			Response  struct {
				Behavior     string `json:"behavior"`
				UpdatedInput struct {
					Answers map[string]string `json:"answers"`
				} `json:"updatedInput"`
			} `json:"response"`
		} `json:"response"`
	}
	if err = json.Unmarshal(frame, &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Response.RequestID != "native-question" || reply.Response.Response.Behavior != "allow" || reply.Response.Response.UpdatedInput.Answers["Choose a color"] != "Blue, Red" {
		t.Fatalf("incorrect reply: %s", frame)
	}
	update = receiveClaudeInteraction(t, p, fmt.Sprintf(`{"type":"user","session_id":%q,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tool-1","content":"answered"}]}}`, p.expected))
	if len(update.Events) != 2 || update.Events[0].Delivery.State != "acknowledged" || update.Events[1].Kind != "resolved" {
		t.Fatalf("native resolution not observed: %+v", update)
	}
	if _, err = p.Encode(taskinteraction.InteractionMessage{ID: id, Kind: "steer", TurnID: p.turnID, Text: "guidance"}); err == nil {
		t.Fatal("unsupported steering accepted")
	}
}

func TestClaudeInteractionDoesNotPromoteToolApprovalToQuestion(t *testing.T) {
	p := initializedClaudeInteraction(t)
	update := receiveClaudeInteraction(t, p, `{"type":"control_request","request_id":"permission-1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"touch file"}}}`)
	if len(update.Events) != 0 || len(update.Outbound) != 1 || !bytes.Contains(update.Outbound[0], []byte(`"behavior":"deny"`)) {
		t.Fatalf("tool permission was granted or exposed as clarification: %+v", update)
	}
}

func TestClaudeInteractionKeepsChannelOpenForBackgroundAgent(t *testing.T) {
	p := initializedClaudeInteraction(t)
	receiveClaudeInteraction(t, p, `{"type":"system","subtype":"session_state_changed","state":"running"}`)
	receiveClaudeInteraction(t, p, `{"type":"system","subtype":"task_started","task_type":"local_agent","task_id":"agent-1"}`)
	update := receiveClaudeInteraction(t, p, resultLine(p.expected, "intermediate"))
	if update.Done {
		t.Fatal("intermediate result closed input")
	}
	update = receiveClaudeInteraction(t, p, `{"type":"system","subtype":"session_state_changed","state":"idle"}`)
	if update.Done {
		t.Fatal("idle hid running native agent")
	}
	update = receiveClaudeInteraction(t, p, `{"type":"system","subtype":"task_notification","task_id":"agent-1"}`)
	if update.Done {
		t.Fatal("background completion reused an earlier root result")
	}
	receiveClaudeInteraction(t, p, `{"type":"system","subtype":"session_state_changed","state":"running"}`)
	update = receiveClaudeInteraction(t, p, clstreamfixture.InitLine(p.expected))
	if len(update.Events) != 0 {
		t.Fatal("background initialization published another ready event")
	}
	receiveClaudeInteraction(t, p, resultLine(p.expected, "final after background work"))
	update = receiveClaudeInteraction(t, p, `{"type":"system","subtype":"session_state_changed","state":"idle"}`)
	if !update.Done || p.Complete() != nil {
		t.Fatalf("final root result did not complete: %+v", update)
	}
	if _, err := p.Receive([]byte(resultLine(p.expected, "second final"))); err == nil {
		t.Fatal("second completion accepted")
	}
}

func TestClaudeInteractionCannotEraseEarlierProviderFailure(t *testing.T) {
	p := initializedClaudeInteraction(t)
	receiveClaudeInteraction(t, p, `{"type":"system","subtype":"session_state_changed","state":"running"}`)
	failed := errorResultLine(p.expected, "error_during_execution", "provider error")
	receiveClaudeInteraction(t, p, failed)
	receiveClaudeInteraction(t, p, resultLine(p.expected, "later success"))
	receiveClaudeInteraction(t, p, `{"type":"system","subtype":"session_state_changed","state":"idle"}`)
	if p.Complete() == nil {
		t.Fatal("later success erased an earlier native failure")
	}
}

// TestClaudeInteractionSealedResultRequiresSettledSuccessfulRoot keeps the
// frozen interactive-v3 latest-result replay.
func TestClaudeInteractionSealedResultRequiresSettledSuccessfulRoot(t *testing.T) {
	id, err := clidentity.FreshSessionID(clsessionfixture.RootID, clsessionfixture.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	running := `{"type":"system","subtype":"session_state_changed","state":"running"}`
	idle := `{"type":"system","subtype":"session_state_changed","state":"idle"}`
	start := `{"type":"system","subtype":"task_started","task_type":"local_agent","task_id":"agent-1"}`
	settled := `{"type":"system","subtype":"task_notification","task_id":"agent-1"}`
	for _, test := range []struct {
		name    string
		events  []string
		verdict string
	}{
		{"successful root", []string{running, resultLine(id, "final"), idle}, task.VerdictCommitted},
		{"background wakeup still pending", []string{running, start, resultLine(id, "intermediate"), idle, settled}, task.VerdictRejected},
		{"final after background", []string{running, start, resultLine(id, "intermediate"), idle, settled, running, resultLine(id, "final"), idle}, task.VerdictCommitted},
		{"background reinitialization", []string{running, start, resultLine(id, "intermediate"), settled, clstreamfixture.InitLine(id), resultLine(id, "final"), idle}, task.VerdictCommitted},
		{"changed initialization identity", []string{running, clstreamfixture.InitLine("00000000-0000-0000-0000-000000000001"), resultLine(id, "final"), idle}, task.VerdictRejected},
		{"changed initialization permission", []string{running, strings.Replace(clstreamfixture.InitLine(id), `"plan"`, `"bypassPermissions"`, 1), resultLine(id, "final"), idle}, task.VerdictRejected},
		{"prior error retained", []string{running, errorResultLine(id, "error_during_execution", "failed"), resultLine(id, "final"), idle}, task.VerdictRejected},
	} {
		t.Run(test.name, func(t *testing.T) {
			stdout := []byte(strings.Join(append([]string{clstreamfixture.InitLine(id)}, test.events...), "\n") + "\n")
			interpreter := newPreAttributionInteractionInterpreter(clcontract.Mode)
			input := predicate.Input{Seal: clevidence.Seal(stdout, interpreter.Reference())}
			var out bytes.Buffer
			result, evaluateErr := interpreter.Evaluate(input, &clevidence.Evidence{Stdout: stdout}, &out)
			if evaluateErr != nil || result.Verdict != test.verdict {
				t.Fatalf("result %+v err %v", result, evaluateErr)
			}
			if result.Verdict == task.VerdictCommitted && out.String() != "final" {
				t.Fatalf("wrong root answer: %q", out.String())
			}
			if result.Verdict == task.VerdictRejected && out.Len() != 0 {
				t.Fatal("rejected stream wrote answer")
			}
		})
	}
}

func TestCurrentClaudeInteractionStreamsLargeRecordAndWarnsOnUsage(t *testing.T) {
	largeOpaque := strings.Repeat("opaque", (controlrecord.MaxControlRecordSize/6)+4096)
	result := resultLine(clsessionfixture.UUID, "interactive answer")
	result = strings.Replace(result, `,"session_id":`, fmt.Sprintf(`,"opaque":%q,"session_id":`, largeOpaque), 1)
	result = strings.Replace(result, `"input_tokens":12`, `"input_tokens":-1`, 1)
	stdout := []byte(strings.Join([]string{clstreamfixture.InitLine(clsessionfixture.UUID), result, `{"type":"system","subtype":"session_state_changed","state":"idle"}`}, "\n"))
	var answer bytes.Buffer
	interpreter := newInteractionInterpreter(clcontract.Mode)
	input := predicate.Input{Seal: clevidence.Seal(stdout, interpreter.Reference()), ExpectedSession: tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}}
	interpretation, err := interpreter.Evaluate(input, &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || interpretation.Verdict != task.VerdictCommitted || answer.String() != "interactive answer" {
		t.Fatalf("interpretation=%+v answer=%q err=%v", interpretation, answer.String(), err)
	}
	if len(interpretation.Diagnostics) != 1 || interpretation.Diagnostics[0].Code != "optional_usage_unavailable" || strings.Contains(interpretation.Diagnostics[0].Message, "opaque") {
		t.Fatalf("interaction diagnostics=%+v", interpretation.Diagnostics)
	}
}
