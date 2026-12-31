package display

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/display/displaytest"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func show(t *testing.T, output string) []string {
	t.Helper()
	return displaytest.Lines(t, ForTask(taskspec.TaskRecord{}), output)
}

func requireShown(t *testing.T, output string, want ...string) {
	t.Helper()
	displaytest.Require(t, show(t, output), want)
}

func recorded(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func acpLine(fields string) string {
	return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{` + fields + `}}}`
}

// The recorded files are shortened output of OpenCode 2.6.6.
func TestRecordedACPOutput(t *testing.T) {
	requireShown(t, recorded(t, "acp.jsonl"),
		`running call-1 shell []`,
		`running call-1  [sleep 8]`,
		`running call-1  [sleep 8]`,
		`completed call-1  [] exit 0 printed (no output, exit code 0)`,
		`append msg-2 1 MANGO`,
	)
}

func TestRecordedDeclinedQuestion(t *testing.T) {
	requireShown(t, recorded(t, "declined_question.jsonl"),
		`running call-1 question []`,
		`running call-1  [question]`,
		`failed call-1  [question] printed The user dismissed this question`,
	)
}

func TestRecordedRunOutput(t *testing.T) {
	requireShown(t, recorded(t, "run.jsonl"),
		`completed call-1 shell [{"command":"cat a.txt; ls missing-file .","workdir":"/work/notes"}] exit 1 printed hello`+"\nls: missing-file: No such file or directory\n.:\na.txt\n",
		`completed call-2 read [{"path":"/work/notes/a.txt"}] printed Read file /work/notes/a.txt, lines 1-1`+"\n1: hello",
		`replace prt-8 1 a.txt contains “hello,” and missing-file does not exist.`,
	)
}

func TestACPUpdates(t *testing.T) {
	const child = `,"_meta":{"opencode/child-session":{"id":"c","parentID":"s","depth":1}}`
	for name, test := range map[string]struct{ line, want string }{
		"text of a child session": {acpLine(`"sessionUpdate":"agent_message_chunk","messageId":"m","content":{"type":"text","text":"hi"}` + child), `append c/m 1 hi`},
		"tool of a child session": {acpLine(`"sessionUpdate":"tool_call","toolCallId":"t","name":"read","title":"a.go","status":"pending"` + child), `running c/t read [a.go]`},
		"other metadata":          {acpLine(`"sessionUpdate":"agent_message_chunk","messageId":"m","content":{"type":"text","text":"hi"},"_meta":{"x":1}`), `append m 1 hi`},
		"text without message ID": {acpLine(`"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hi"}`), `append  1 hi`},
		"image":                   {acpLine(`"sessionUpdate":"agent_message_chunk","messageId":"m","content":{"type":"image","data":"AAAA"}`), ""},
		"tool without a name":     {acpLine(`"sessionUpdate":"tool_call_update","toolCallId":"t","status":"completed"`), `completed t  []`},
		"several printed texts":   {acpLine(`"sessionUpdate":"tool_call_update","toolCallId":"t","status":"completed","content":[{"type":"content","content":{"type":"text","text":"a"}},{"type":"diff","path":"x"},{"type":"content","content":{"type":"image"}},{"type":"content","content":{"type":"text","text":"b"}}]`), `completed t  [] printed ab`},
		"exit code of no command": {acpLine(`"sessionUpdate":"tool_call_update","toolCallId":"t","status":"completed","rawOutput":{"metadata":{"exit":"door"}}`), `completed t  []`},
		"raw output is a text":    {acpLine(`"sessionUpdate":"tool_call_update","toolCallId":"t","status":"completed","rawOutput":"done"`), `completed t  []`},
		"plan":                    {acpLine(`"sessionUpdate":"plan","entries":[]`), ""},
		"new update":              {acpLine(`"sessionUpdate":"hologram"`), "unknown hologram"},
		"failed request":          {`{"jsonrpc":"2.0","id":3,"error":{"code":-32603,"message":"No model"}}`, "error: No model"},
		"other notification":      {`{"jsonrpc":"2.0","method":"x/y","params":{}}`, ""},
		"tool without ID":         {acpLine(`"sessionUpdate":"tool_call","name":"read"`), "unreadable missing_field"},
		"child without ID":        {acpLine(`"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hi"},"_meta":{"opencode/child-session":{}}`), "unreadable missing_field"},
		"update without kind":     {acpLine(`"title":"x"`), "unreadable missing_field"},
		"no update":               {`{"jsonrpc":"2.0","method":"session/update","params":{}}`, "unreadable missing_field"},
	} {
		t.Run(name, func(t *testing.T) { requireOne(t, test.line, test.want) })
	}
}

func TestRunEvents(t *testing.T) {
	for name, test := range map[string]struct{ line, want string }{
		"tool of OpenCode 1":   {`{"type":"tool_use","part":{"id":"p","callID":"c","tool":"bash","state":{"status":"completed","title":"List files","input":{"command":"ls"},"output":"a\n","metadata":{"exit":0}}}}`, "completed c bash [List files] exit 0 printed a\n"},
		"failed tool":          {`{"type":"tool_use","part":{"id":"c","tool":"read","state":{"status":"error","input":{"path":"x"},"error":"no such file"}}}`, `failed c read [{"path":"x"}] printed no such file`},
		"text without ID":      {`{"type":"text","part":{"type":"text","text":"hi"}}`, `append  1 hi`},
		"reasoning":            {`{"type":"reasoning","part":{"type":"reasoning","text":"hm"}}`, ""},
		"error of OpenCode 1":  {`{"type":"error","error":{"name":"APIError","data":{"message":"Overloaded"}}}`, "error: Overloaded"},
		"error of OpenCode 2":  {`{"type":"error","error":{"name":"APIError","message":"Overloaded"}}`, "error: Overloaded"},
		"error with only name": {`{"type":"error","error":{"name":"MessageAborted","data":{}}}`, "error: MessageAborted"},
		"new event":            {`{"type":"hologram"}`, "unknown hologram"},
		"text without part":    {`{"type":"text"}`, "unreadable missing_field"},
		"tool without state":   {`{"type":"tool_use","part":{"id":"c","tool":"read"}}`, "unreadable missing_field"},
	} {
		t.Run(name, func(t *testing.T) { requireOne(t, test.line, test.want) })
	}
}

// requireOne expects one output, or none for an empty want. An unreadable line is
// unreadable as a whole.
func requireOne(t *testing.T, line, want string) {
	t.Helper()
	if want == "" {
		requireShown(t, line)
		return
	}
	requireShown(t, line, strings.Replace(want, "unreadable ", fmt.Sprintf("unreadable 0+%d ", len(line)), 1))
}

// A broken line is reported, and the lines around it are still shown.
func TestBrokenLines(t *testing.T) {
	text := acpLine(`"sessionUpdate":"agent_message_chunk","messageId":"m","content":{"type":"text","text":"hi"}`)
	for name, line := range map[string]string{"cut": text[:60], "no object": `[1]`, "no JSON": "warning: x"} {
		t.Run(name, func(t *testing.T) {
			got := show(t, text+"\n"+line+"\n"+text+"\n")
			if len(got) != 3 || got[0] != `append m 1 hi` || !strings.HasPrefix(got[1], "unreadable ") || got[2] != got[0] {
				t.Errorf("shown %q", got)
			}
		})
	}
}
