package display

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/testsupport/displayfixture"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func show(t *testing.T, lines ...string) []string {
	t.Helper()
	return displayfixture.Show(t, ForTask(taskspec.TaskRecord{}), strings.Join(lines, "\n")+"\n")
}

// The recorded file is shortened output of Claude Code 2.1.358: guidance during
// a tool, and guidance that got its own answer.
func TestRecordedGuidedOutput(t *testing.T) {
	recorded, err := os.ReadFile("testdata/guided.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	displayfixture.RequireShown(t, show(t, strings.TrimSpace(string(recorded))), []string{
		"running tool-1 Bash [sleep 6]",
		"completed tool-1  [] printed (Bash completed with no output)",
		"replace event-9/0 1 " + "In the autumn of 1874, Tobias Wren climbed the hundred and twelve steps of the lighthouse each dusk, carrying oil for the lamp and a heel of bread for the gull that waited at the gallery rail. When the great storm came, the keeper stayed awake for three nights, turning the stalled lens by hand so that its beam would keep sweeping the black water. On the fourth morning a battered schooner slipped safely past the rocks, and its crew rang their bell until the sound reached the tower, where the keeper had finally fallen asleep.",
		"replace event-15/0 1 KIWI",
	})
}

func assistantLine(content, more string) string {
	return `{"type":"assistant","uuid":"e","message":{"content":[` + content + `]}` + more + `}`
}

func userLine(content, more string) string {
	return `{"type":"user","message":{"role":"user","content":` + content + `}` + more + `}`
}

func TestToolsSayWhatTheyDoAndHowTheyEnded(t *testing.T) {
	const nested = `,"parent_tool_use_id":"agent"`
	displayfixture.RequireShown(t, show(
		t,
		assistantLine(`{"type":"tool_use","id":"a","name":"Read","input":{"file_path":"x.go","limit":5}},{"type":"tool_use","id":"b","name":"mcp__docs__find","input":{"query":"q","n":1}},{"type":"server_tool_use","id":"c","name":"web_search","input":{"query":"go"}}`, ""),
		userLine(`[{"type":"tool_result","tool_use_id":"a","is_error":true,"content":"no such file"},{"type":"text","text":"given"},{"type":"tool_result","tool_use_id":"b","content":[{"type":"text","text":"one"},{"type":"image"},{"type":"text","text":" two"}]}]`, ""),
		assistantLine(`{"type":"text","text":"nested"},{"type":"tool_use","id":"a","name":"Bash","input":{"command":"ls"}}`, nested),
		userLine(`[{"type":"tool_result","tool_use_id":"a","content":null}]`, nested),
	), []string{
		"running a Read [x.go]", `running b mcp__docs__find [{"query":"q","n":1}]`, `running c web_search [{"query":"go"}]`,
		"failed a  [] printed no such file", "completed b  [] printed one two",
		"replace agent/e/0 1 nested", "running agent/a Bash [ls]", "completed agent/a  [] printed ",
	})
}

func TestReportsAboutTheRunAreNotices(t *testing.T) {
	displayfixture.RequireShown(t, show(
		t,
		assistantLine(`{"type":"text","text":"Please run /login"}`, `,"error":"authentication_failed"`),
		`{"type":"result","subtype":"success","is_error":true,"result":"Please run /login"}`,
		`{"type":"result","subtype":"error_during_execution","is_error":true,"errors":["first","second"]}`,
		`{"type":"system","subtype":"informational","level":"warning","content":"blocked by hook"}`,
		`{"type":"system","subtype":"informational","level":"info","content":"a tip"}`,
		assistantLine(`{"type":"brand_new"}`, ""),
	), []string{"error: Please run /login", "error: first", "error: second", "warning: blocked by hook", "unknown brand_new"})
}

func TestWhatTheAgentWasGivenOrThoughtIsNotShown(t *testing.T) {
	displayfixture.RequireShown(t, show(
		t,
		userLine(`"the brief"`, `,"isReplay":true`), userLine(`[{"type":"text","text":"a notification"}]`, ""),
		assistantLine(`{"type":"thinking","thinking":"private"},{"type":"redacted_thinking","data":"x"}`, ""),
		`{"type":"control_request","request_id":"q","request":{"subtype":"can_use_tool"}}`, `{"type":"stream_event","event":{}}`,
		`{"type":"system","subtype":"init","tools":[]}`,
	), nil)
}

func TestDamagedLinesAreNamedAndTheRestIsShown(t *testing.T) {
	good := assistantLine(`{"type":"text","text":"fine"}`, "")
	for _, damaged := range []string{
		`{"type":"assistant","uuid":"e","message":{"content":[{"type":"text","text":"cut`,
		`[]`, `{}`, `{"type":7}`, `{"type":"assistant","message":{"content":[]}}`, `{"type":"assistant","uuid":"e"}`, `{"type":"user"}`,
		assistantLine(`{"type":"text"}`, ""), assistantLine(`{"type":"tool_use","name":"Bash"}`, ""), assistantLine(`{"type":"tool_use","id":"a","name":"Bash","input":"ls"}`, ""),
		assistantLine(`{"type":"text","text":"x"}`, `,"parent_tool_use_id":7`), userLine(`[{"type":"tool_result"}]`, ""), userLine(`7`, ""),
		`{"type":"system","subtype":"informational","level":"warning"}`, `{"type":"result","errors":"text"}`,
	} {
		shown := show(t, damaged, good)
		if len(shown) != 2 || !strings.HasPrefix(shown[0], fmt.Sprintf("unreadable 0+%d ", len(damaged))) || shown[1] != "replace e/0 1 fine" {
			t.Errorf("%s: %q", damaged, shown)
		}
	}
}
