package display

import (
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/display/displaytest"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func requireShown(t *testing.T, output string, want ...string) {
	t.Helper()
	displaytest.Require(t, displaytest.Lines(t, ForTask(taskspec.TaskRecord{}), output), want)
}

// The recorded file is shortened output of agy 1.6.7.
func TestRecordedACPOutput(t *testing.T) {
	data, err := os.ReadFile("testdata/acp.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	requireShown(t, string(data),
		`running call-1 run_command [sleep 12]`,
		"completed call-1 run_command [sleep 12] exit 0 printed Duration: 12s\nCommand exited with code 0.\n\nNo output from the command.",
		`running call-2 manage_task [Run manage_task]`,
		`completed call-2 manage_task [Run manage_task]`,
		`append step-7 1 MANGO`,
	)
}

func TestACPFrames(t *testing.T) {
	requireShown(t, `{"jsonrpc":"2.0","id":2,"error":{"code":-32000,"message":"Sign in first"}}`, "error: Sign in first")
	requireShown(t, `{"jsonrpc":"2.0","id":"delegate-brief","result":{"stopReason":"end_turn"}}`)
	requireShown(t, `{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"tool_call_update","toolCallId":"c","name":"run_command","title":"ls","status":"failed","rawOutput":"permission denied"}}}`,
		"failed c run_command [ls]")
}

func TestPrintedObject(t *testing.T) {
	const head = `{"conversation_id":"123e4567-e89b-12d3-a456-426614174000",`
	requireShown(t, head+`"status":"SUCCESS","response":"Done.\n"}`, "replace response 1 Done.\n")
	requireShown(t, head+`"status":"ERROR","response":"Working.","error":"agent executor error"}`, "replace response 1 Working.", "error: agent executor error")
	requireShown(t, head+`"status":"ERROR","response":"","error":"not signed in"}`, "error: not signed in")
	requireShown(t, `{"status":"SUCCESS"}`, "unreadable 0+20 missing_field")
	requireShown(t, `{"other":1}`, "unreadable 0+11 missing_field")
}
