package streamfixture

import (
	"encoding/json"
	"fmt"

	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
)

// Positions in NativeFollowUpTrace. The trace is a sanitized structural copy
// of a sealed native print invocation: one caller turn whose background shell
// work finished after the principal result, followed by two provider-native
// task-notification cycles with repeated same-session init events.
const (
	TracePrincipal      = 8
	TraceFirstInit      = 13
	TraceFirstFollowUp  = 18
	TraceSecondInit     = 20
	TraceSecondFollowUp = 23
	TracePrincipalText  = "principal answer"
)

func NativeFollowUpTrace() []string {
	s := clsessionfixture.UUID
	return []string{
		fmt.Sprintf(`{"type":"system","subtype":"hook_started","session_id":%q,"hook_id":"hook-1"}`, s),
		fmt.Sprintf(`{"type":"system","subtype":"hook_response","session_id":%q,"hook_id":"hook-1","outcome":"success"}`, s),
		fmt.Sprintf(`{"type":"system","subtype":"ui_invalidate","session_id":%q,"event":"refresh"}`, s),
		WriteInitLine(s),
		fmt.Sprintf(`{"type":"assistant","session_id":%q,"message":{"content":[{"type":"tool_use","id":"tool-1","name":"Bash","input":{"command":"true"}}]}}`, s),
		fmt.Sprintf(`{"type":"system","subtype":"task_started","session_id":%q,"task_id":"bg-1","task_type":"local_bash","is_backgrounded":true}`, s),
		fmt.Sprintf(`{"type":"user","session_id":%q,"message":{"content":[{"type":"tool_result","tool_use_id":"tool-1","content":"started"}]}}`, s),
		fmt.Sprintf(`{"type":"assistant","session_id":%q,"message":{"content":[{"type":"text","text":"interim"}]}}`, s),
		AttributedResultLine(TracePrincipalText, `,"result_index":0`, 12, "0.4747"),
		fmt.Sprintf(`{"type":"system","subtype":"task_updated","session_id":%q,"task_id":"bg-1","patch":{"status":"completed"}}`, s),
		fmt.Sprintf(`{"type":"system","subtype":"task_notification","session_id":%q,"task_id":"bg-1","status":"completed"}`, s),
		fmt.Sprintf(`{"type":"system","subtype":"background_tasks_changed","session_id":%q,"tasks":[]}`, s),
		fmt.Sprintf(`{"type":"system","subtype":"ui_invalidate","session_id":%q,"event":"refresh"}`, s),
		WriteInitLine(s),
		fmt.Sprintf(`{"type":"system","subtype":"task_updated","session_id":%q,"task_id":"bg-2","patch":{"status":"completed"}}`, s),
		fmt.Sprintf(`{"type":"system","subtype":"task_notification","session_id":%q,"task_id":"bg-2","status":"completed"}`, s),
		fmt.Sprintf(`{"type":"assistant","session_id":%q,"message":{"content":[{"type":"thinking","thinking":"neutral"}]}}`, s),
		fmt.Sprintf(`{"type":"assistant","session_id":%q,"message":{"content":[{"type":"text","text":"neutral follow-up"}]}}`, s),
		AttributedResultLine("neutral follow-up", NotificationAttribution(1), 1, "0.4982"),
		fmt.Sprintf(`{"type":"system","subtype":"ui_invalidate","session_id":%q,"event":"refresh"}`, s),
		WriteInitLine(s),
		fmt.Sprintf(`{"type":"assistant","session_id":%q,"message":{"content":[{"type":"text","text":"neutral second follow-up"}]}}`, s),
		fmt.Sprintf(`{"type":"rate_limit_event","session_id":%q,"rate_limit_info":{"status":"allowed"}}`, s),
		AttributedResultLine("neutral second follow-up", NotificationAttribution(2), 1, "0.5157"),
	}
}

func AttributedResultLine(answer, attribution string, numTurns int, cost string) string {
	result, err := json.Marshal(answer)
	if err != nil {
		panic(err)
	}
	session, err := json.Marshal(clsessionfixture.UUID)
	if err != nil {
		panic(err)
	}
	// Keep attribution as supplied so malformed and duplicate fields reach the parser.
	return fmt.Sprintf(`{"type":"result","subtype":"success","is_error":false,"result":%s,"stop_reason":"end_turn","session_id":%s,"permission_denials":[],"queued_turn_count":0,"terminal_reason":"completed","usage":{"input_tokens":12,"output_tokens":8},"modelUsage":{"claude-test":{"inputTokens":12,"outputTokens":8,"costUSD":%s}},"total_cost_usd":%s,"duration_ms":1500,"num_turns":%d%s}`, result, session, cost, cost, numTurns, attribution)
}

func NotificationAttribution(index int) string {
	return fmt.Sprintf(`,"result_index":%d,"origin":{"kind":"task-notification","producer":"session-task","runId":"run-%d"}`, index, index)
}

func WithTraceLine(index int, line string) func([]string) []string {
	return func(lines []string) []string {
		lines[index] = line
		return lines
	}
}
