package display

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func converter(interactive bool) display.Converter {
	var record taskspec.TaskRecord
	record.RequestedConfig.Interactive = interactive
	return ForTask(record)
}

// show converts every line and writes each output as one short line.
func show(t *testing.T, converter display.Converter, output string) []string {
	t.Helper()
	var shown []string
	semantic, read := providerjson.Records(strings.NewReader(output), strings.NewReader(output), func(line providerjson.Value, _ uint64) error {
		return converter.Line(line, func(sent display.Output) error {
			shown = append(shown, brief(sent))
			return nil
		})
	})
	if err := errors.Join(semantic, read); err != nil {
		t.Fatal(err)
	}
	return shown
}

func brief(sent display.Output) string {
	switch sent.Kind {
	case display.KindText:
		return fmt.Sprintf("%s %s %d %s", sent.Text.Mode, sent.Text.Item, sent.Text.Part, sent.Text.Text)
	case display.KindTool:
		tool := sent.Tool
		line := fmt.Sprintf("%s %s %s [%s]", tool.Status, tool.Item, tool.Name, tool.Summary)
		if tool.ExitCode != nil {
			line += fmt.Sprintf(" exit %d", *tool.ExitCode)
		}
		if tool.Output != nil {
			line += " printed " + tool.Output.Tail
		}
		return line
	case display.KindNotice:
		return fmt.Sprintf("%s: %s", sent.Notice.Level, sent.Notice.Text)
	case display.KindUnknown:
		return "unknown " + sent.Unknown.Name
	case display.KindUnreadable:
		return fmt.Sprintf("unreadable %d+%d %s", sent.Unreadable.Offset, sent.Unreadable.Length, sent.Unreadable.Reason)
	}
	return "no kind"
}

func requireShown(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("shown:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func recorded(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// The recorded files are shortened output of codex-cli 0.180.0.
func TestRecordedExecOutput(t *testing.T) {
	const cat, missing, edit = "[/bin/zsh -lc 'cat calc.go']", "[/bin/zsh -lc 'sleep 4; ls missing-file']", "[update /work/calc/calc.go]"
	requireShown(t, show(t, converter(false), recorded(t, "exec.jsonl")), []string{
		"warning: Codex is ignoring 1 unrecognized configuration setting.",
		"running item_11 exec []",
		"running item_12 command " + cat,
		"completed item_12 command " + cat + " exit 0 printed package calc\n\n// Add returns the sum.\nfunc Add(a, b int) int { return a - b }\n",
		"ended item_11 exec []",
		"replace item_13 1 Step 2: Running expected failure; leaving it unfixed.\n",
		"running item_15 command " + missing,
		"failed item_15 command " + missing + " exit 1 printed ls: missing-file: No such file or directory\n",
		"running item_20 file_change " + edit,
		"completed item_20 file_change " + edit,
		"replace item_24 1 Changed `calc.go` so `Add` returns `a + b`.",
	})
}

func TestRecordedReviewOutput(t *testing.T) {
	const diff = "[/bin/zsh -lc 'git diff HEAD -- calc.go']"
	requireShown(t, show(t, converter(false), recorded(t, "review.jsonl")), []string{
		"running item_14 exec []",
		"running item_15 command " + diff,
		"completed item_15 command " + diff + " exit 0 printed -func Add(a, b int) int { return a + b }\n+func Add(a, b int) int { return a - b }\n",
		"ended item_14 exec []",
		"replace item_29 1 The only changed function subtracts instead of adding, violating its documented contract. Isolated regression tests pass at HEAD and fail for the working copy; `go vet ./...` passes.\n\nReview comment:\n\n- [P2] Restore addition in Add — /work/calc/calc.go:4-4\n  For ordinary inputs such as `Add(2, 3)`, the function now returns `-1` instead of `5`. This contradicts the documented sum contract and regresses the previous behavior; use addition rather than subtraction.",
	})
}

func TestRecordedInteractiveOutput(t *testing.T) {
	const turn, last = "thread-1/turn-1/", "[/bin/zsh -c 'sleep 3; echo done']"
	want := []string{"warning: Codex is ignoring 1 unrecognized configuration setting."}
	for _, piece := range []string{"I", "’ll", " read", " `", "calc", ".go", "`,", " ask", " greeting", " choice", ",", " then", " wait", " for", " reply", ".\n"} {
		want = append(want, "append "+turn+"msg-1 1 "+piece)
	}
	requireShown(t, show(t, converter(true), recorded(t, "appserver.jsonl")), append(
		want,
		"replace "+turn+"msg-1 1 I’ll read `calc.go`, ask greeting choice, then wait for reply.\n",
		"replace "+turn+"call-ask 1 Which greeting should begin your addition poem?\n- Hello\n- Hi",
		"running "+turn+"sleep-1 sleep []",
		"ended "+turn+"sleep-1 sleep []",
		"running "+turn+"exec-1 command "+last,
		"completed "+turn+"exec-1 command "+last+" exit 0 printed done\n",
		"replace "+turn+"msg-2 1 Hi, numbers meet,  \nSmall sums grow sweet.  \nOne joins two,  \nThree comes through.  \nFour adds five,  \nNine springs alive.  \nPebbles in rows,  \nTotal grows.  \nParts unite,  \nSums shine bright.  \nMore friends arrive,  \nAddition thrives.",
	))
}

// Both formats describe one item in the same way, whatever their spelling.
func TestItemsInBothSpellings(t *testing.T) {
	for name, test := range map[string]struct{ exec, server, want string }{
		"declined command": {
			`{"id":"i","type":"command_execution","command":"rm x","aggregated_output":"","exit_code":null,"status":"declined"}`,
			`{"id":"i","type":"commandExecution","command":"rm x","aggregatedOutput":null,"exitCode":null,"status":"declined"}`,
			"declined i command [rm x] printed ",
		},
		"file changes": {
			`{"id":"i","type":"file_change","changes":[{"path":"a","kind":"add"},{"path":"b","kind":"delete"}],"status":"failed"}`,
			`{"id":"i","type":"fileChange","changes":[{"path":"a","kind":{"type":"add"},"diff":"+"},{"path":"b","kind":{"type":"delete"},"diff":"-"}],"status":"failed"}`,
			"failed i file_change [add a\ndelete b]",
		},
		"server tool that answered": {
			`{"id":"i","type":"mcp_tool_call","server":"docs","tool":"find","arguments":{"q":1},"result":{"content":[{"type":"text","text":"one"},{"type":"image"},{"type":"text","text":" two"}],"structured_content":null},"error":null,"status":"completed"}`,
			`{"id":"i","type":"mcpToolCall","server":"docs","tool":"find","arguments":{"q":1},"result":{"content":[{"type":"text","text":"one"},{"type":"image"},{"type":"text","text":" two"}],"structuredContent":null},"error":null,"status":"completed"}`,
			`completed i docs.find [{"q":1}] printed one two`,
		},
		"server tool that failed": {
			`{"id":"i","type":"mcp_tool_call","server":"docs","tool":"find","arguments":{},"result":null,"error":{"message":"gone"},"status":"failed"}`,
			`{"id":"i","type":"mcpToolCall","server":"docs","tool":"find","arguments":{},"result":null,"error":{"message":"gone"},"status":"failed"}`,
			"failed i docs.find [{}] printed gone",
		},
		"other agent": {
			`{"id":"i","type":"collab_tool_call","tool":"spawn_agent","prompt":"look","status":"interrupted"}`,
			`{"id":"i","type":"collabAgentToolCall","tool":"spawn_agent","prompt":"look","status":"interrupted"}`,
			"interrupted i spawn_agent [look]",
		},
		"web search": {
			`{"id":"i","type":"web_search","call_id":"c","query":"go","action":{"type":"search"}}`,
			`{"id":"i","type":"webSearch","query":"go","action":{"type":"search"}}`,
			"ended i web_search [go]",
		},
		"new item": {`{"id":"i","type":"brand_new"}`, `{"id":"i","type":"brand_new"}`, "unknown brand_new"},
	} {
		server := strings.Replace(test.want, " i ", " th/tu/i ", 1)
		requireShown(t, show(t, converter(false), `{"type":"item.completed","item":`+test.exec+"}\n"), []string{test.want})
		requireShown(t, show(t, converter(true), `{"method":"item/completed","params":{"threadId":"th","turnId":"tu","item":`+test.server+"}}\n"), []string{server})
		if t.Failed() {
			t.Fatal(name)
		}
	}
}

func TestExecEvents(t *testing.T) {
	requireShown(t, show(t, converter(false), strings.Join([]string{
		`{"type":"item.updated","item":{"id":"p","type":"todo_list","items":[{"text":"first","completed":true},{"text":"second","completed":false}]}}`,
		`{"type":"item.completed","item":{"id":"r","type":"reasoning","text":"thought"}}`,
		`{"type":"item.started","item":{"id":"m","type":"agent_message","text":""}}`,
		`{"type":"error","message":"retrying"}`,
		`{"type":"turn.failed","error":{"message":"no access"}}`,
		`{"type":"turn.paused"}`,
	}, "\n")), []string{
		"running p todo_list [[x] first\n[ ] second]", "error: retrying", "error: no access", "unknown turn.paused",
	})
}

func TestInteractiveNotifications(t *testing.T) {
	requireShown(t, show(t, converter(true), strings.Join([]string{
		`{"method":"turn/plan/updated","params":{"threadId":"th","turnId":"tu","plan":[{"step":"a","status":"completed"},{"step":"b","status":"inProgress"},{"step":"c","status":"pending"}]}}`,
		`{"method":"error","params":{"error":{"message":"busy"},"willRetry":true,"threadId":"th","turnId":"tu"}}`,
		`{"method":"configWarning","params":{"summary":"old key"}}`,
		`{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"tu","status":"failed","error":{"message":"stopped"}}}}`,
		`{"method":"account/updated","params":{}}`,
		`{"id":7,"error":{"message":"private reply"}}`,
		`{"id":8,"method":"item/agentMessage/delta","params":{"threadId":"th","turnId":"tu","itemId":"i","delta":"a request"}}`,
	}, "\n")), []string{
		"running th/tu/plan todo_list [[x] a\n[>] b\n[ ] c]", "error: busy", "warning: old key", "error: stopped",
	})
}

func TestDamagedLinesAreNamedAndTheRestIsShown(t *testing.T) {
	const good = `{"type":"item.completed","item":{"id":"m","type":"agent_message","text":"fine"}}`
	for _, damaged := range []string{
		`{"type":"item.completed","item":{"id":"m","type":"agent_message","text":"cut`,
		`[]`, `{}`, `{"type":7}`, `{"type":"item.completed"}`, `{"type":"item.completed","item":null}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"no id"}}`,
		`{"type":"item.completed","item":{"id":"m","type":"agent_message","text":7}}`,
		`{"type":"item.completed","item":{"id":"m","type":"command_execution","exit_code":"no"}}`,
		`{"type":"item.completed","item":{"id":"m","type":"file_change","changes":{}}}`,
		`{"type":"turn.failed","error":"text"}`,
	} {
		shown := show(t, converter(false), damaged+"\n"+good+"\n")
		if len(shown) != 2 || !strings.HasPrefix(shown[0], fmt.Sprintf("unreadable 0+%d ", len(damaged))) || shown[1] != "replace m 1 fine" {
			t.Errorf("%s: %q", damaged, shown)
		}
	}
}

func TestLongListsAreShortenedAndSaySo(t *testing.T) {
	changes := strings.TrimSuffix(strings.Repeat(`{"path":"`+strings.Repeat("p", 100)+`","kind":"add"},`, 1000), ",")
	line := `{"type":"item.completed","item":{"id":"i","type":"file_change","changes":[` + changes + `],"status":"completed"}}`
	err := converter(false).Line(providerjson.Value{Reader: strings.NewReader(line), End: int64(len(line))}, func(sent display.Output) error {
		if len(sent.Tool.Summary) != display.MaxSummaryBytes || !sent.Tool.SummaryTruncated {
			t.Errorf("%d bytes, truncated %v", len(sent.Tool.Summary), sent.Tool.SummaryTruncated)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
