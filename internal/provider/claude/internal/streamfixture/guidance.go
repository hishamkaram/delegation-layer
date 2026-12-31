package streamfixture

import (
	"fmt"
	"strings"

	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
)

// BriefID is the identity Claude gave the initial input of these traces.
const BriefID = "53c96f84-de1f-da04-7199-abc2ca46f982"

// The guidance records below are sanitized structural copies of Claude Code
// 2.1.358 output, captured with --replay-user-messages.

// EchoLine is host input that Claude printed back when it read it.
func EchoLine(id string) string {
	return fmt.Sprintf(`{"type":"user","message":{"role":"user","content":"host input"},"session_id":%q,"parent_tool_use_id":null,"uuid":%q,"timestamp":"2026-12-31T08:52:11.032Z","isReplay":true,"isSynthetic":true,"origin":{"kind":"unclassified"}}`, clsessionfixture.UUID, id)
}

// CallerAttribution is the metadata of the initial input's result. ids are the
// messages Claude read during that turn, the initial input first.
func CallerAttribution(index int, ids ...string) string {
	return fmt.Sprintf(`,"result_index":%d,"user_message_uuids":%s`, index, messageIDs(ids))
}

// GuidanceAttribution is the metadata of a later result that answers guidance.
func GuidanceAttribution(index int, ids ...string) string {
	return CallerAttribution(index, ids...) + `,"origin":{"kind":"unclassified"}`
}

// BlockedGuidanceLine is the result of guidance that a UserPromptSubmit hook
// kept from Claude.
func BlockedGuidanceLine(index int, ids ...string) string {
	return fmt.Sprintf(`{"type":"result","subtype":"success","is_error":false,"duration_api_ms":0,"num_turns":0,"stop_reason":null,"session_id":%q,"total_cost_usd":0.1,"safety_stops":0,"usage":{"input_tokens":0,"output_tokens":0},"modelUsage":{},"permission_denials":[],"queued_turn_count":0,"result":"UserPromptSubmit operation blocked by hook:\nprivate hook text"%s}`, clsessionfixture.UUID, GuidanceAttribution(index, ids...))
}

func messageIDs(ids []string) string {
	return `["` + strings.Join(ids, `","`) + `"]`
}
