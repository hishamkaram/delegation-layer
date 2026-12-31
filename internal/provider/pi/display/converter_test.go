package display

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/display/displaytest"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func shown(t *testing.T, lines ...string) []string {
	t.Helper()
	return displaytest.Lines(t, ForTask(taskspec.TaskRecord{}), strings.Join(lines, "\n")+"\n")
}

// The lines follow the events that Pi documents for its JSON and RPC modes.
func TestARunShowsItsTextToolsAndEnd(t *testing.T) {
	lines := []string{
		`{"type":"agent_start"}`,
		`{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"the brief"}]}}`,
		`{"type":"message_update","message":{"role":"assistant","content":[]},"assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"Let"}}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"hm"},{"type":"text","text":"Let me look."},{"type":"toolCall","id":"c1","name":"bash","arguments":{}},{"type":"text","text":"Then more."}],"stopReason":"toolUse"}}`,
		`{"type":"tool_execution_start","toolCallId":"c1","toolName":"bash","args":{"command":"ls -l","timeout":5}}`,
		`{"type":"tool_execution_update","toolCallId":"c1","toolName":"bash","args":{},"partialResult":{"content":[{"type":"text","text":"cal"}]}}`,
		`{"type":"tool_execution_end","toolCallId":"c1","toolName":"bash","result":{"content":[{"type":"text","text":"calc.go\n"}]},"isError":false}`,
		`{"type":"tool_execution_start","toolCallId":"c2","toolName":"read","args":{"path":"missing"}}`,
		`{"type":"tool_execution_end","toolCallId":"c2","toolName":"read","result":{"content":[{"type":"text","text":"no such file"}]},"isError":true}`,
		`{"type":"agent_end","messages":[]}`,
		`{"type":"agent_settled","aborted":false}`,
	}
	// Pi gives messages no ID, so the place of the line names the message.
	item := fmt.Sprintf("replace message-%d", len(strings.Join(lines[:3], "\n"))+1)
	displaytest.Require(t, shown(t, lines...), []string{
		item + "-2 1 Let me look.",
		item + "-4 1 Then more.",
		"running c1 bash [ls -l]",
		"completed c1 bash [] printed calc.go\n",
		`running c2 read [{"path":"missing"}]`,
		"failed c2 read [] printed no such file",
	})
}

func TestProblemsAreShownAsNotices(t *testing.T) {
	for name, test := range map[string]struct {
		line string
		want []string
	}{
		"failed message":          {`{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"overloaded"}}`, []string{"error: overloaded"}},
		"retry":                   {`{"type":"auto_retry_start","attempt":1,"maxAttempts":3,"delayMs":2000,"errorMessage":"overloaded"}`, []string{"warning: overloaded"}},
		"retry that worked":       {`{"type":"auto_retry_end","success":true,"attempt":1}`, nil},
		"retry that failed":       {`{"type":"auto_retry_end","success":false,"attempt":3,"finalError":"gave up"}`, []string{"error: gave up"}},
		"extension error":         {`{"type":"extension_error","extensionPath":"/x.ts","event":"turn_end","error":"boom"}`, []string{"warning: boom"}},
		"refused command":         {`{"id":"delegate-brief","type":"response","command":"prompt","success":false,"error":"No API key"}`, []string{"error: No API key"}},
		"accepted command":        {`{"id":"delegate-brief","type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}`, nil},
		"extension warning":       {`{"type":"extension_ui_request","id":"1","method":"notify","message":"careful","notifyType":"warning"}`, []string{"warning: careful"}},
		"extension info":          {`{"type":"extension_ui_request","id":"1","method":"notify","message":"hello","notifyType":"info"}`, nil},
		"extension status":        {`{"type":"extension_ui_request","id":"1","method":"setStatus","statusKey":"k","statusText":"x"}`, nil},
		"declined question":       {`{"type":"extension_ui_request","id":"1","method":"confirm","title":"Trust this folder?","message":"It is new."}`, []string{"warning: " + unanswered + "Trust this folder?"}},
		"unknown event":           {`{"type":"brand_new_event"}`, []string{"unknown brand_new_event"}},
		"extension's own message": {`{"type":"message_end","message":{"role":"custom","customType":"note","content":"hi"}}`, nil},
	} {
		t.Run(name, func(t *testing.T) { displaytest.Require(t, shown(t, test.line), test.want) })
	}
}

func TestALongQuestionStaysOneNotice(t *testing.T) {
	got := shown(t, `{"type":"extension_ui_request","id":"1","method":"input","title":"`+strings.Repeat("x", 3*maxTitleBytes)+`"}`)
	if len(got) != 1 || !strings.HasPrefix(got[0], "warning: "+unanswered+"xxx") || len(got[0]) > len("warning: ")+len(unanswered)+maxTitleBytes {
		t.Fatalf("%d notices, first has %d bytes", len(got), len(got[0]))
	}
}

func TestCompactionIsOneItem(t *testing.T) {
	const start = `{"type":"compaction_start","reason":"threshold"}`
	for name, test := range map[string]struct {
		end  string
		want []string
	}{
		"completed": {`{"type":"compaction_end","reason":"threshold","aborted":false,"willRetry":false}`, []string{"completed compaction context_compaction [threshold]"}},
		"aborted":   {`{"type":"compaction_end","reason":"threshold","aborted":true,"willRetry":false}`, []string{"interrupted compaction context_compaction [threshold]"}},
		"failed":    {`{"type":"compaction_end","reason":"threshold","aborted":false,"willRetry":false,"errorMessage":"too long"}`, []string{"failed compaction context_compaction [threshold]", "warning: too long"}},
	} {
		t.Run(name, func(t *testing.T) {
			displaytest.Require(t, shown(t, start, test.end), append([]string{"running compaction context_compaction [threshold]"}, test.want...))
		})
	}
}

func TestUnreadableOutputIsNamed(t *testing.T) {
	for _, line := range []string{
		`{"type":"tool_execution_end","toolCallId":"c1","toolName":"read","result":{},"isError":"no"}`,
		`{"type":"message_end","message":{"role":"assistant","content":"text"}}`,
		`{"type":"tool_execution_start","toolName":"read"}`,
	} {
		if got := shown(t, line); len(got) != 1 || !strings.HasPrefix(got[0], "unreadable 0+") {
			t.Errorf("%s: shown %q", line, got)
		}
	}
}
