package eventfixture

import (
	"fmt"
	"strings"
)

func StepStart(session string) string {
	return fmt.Sprintf(`{"type":"step_start","sessionID":%q,"part":{"type":"step-start"}}`, session)
}

func Text(session, text string) string {
	return fmt.Sprintf(`{"type":"text","sessionID":%q,"part":{"type":"text","text":%q}}`, session, text)
}

func Tool(session, tool string) string {
	return fmt.Sprintf(`{"type":"tool_use","sessionID":%q,"part":{"type":"tool","tool":%q,"state":{"status":"completed"}}}`, session, tool)
}

func StepFinish(session, reason, tokens, cost string) string {
	return fmt.Sprintf(`{"type":"step_finish","sessionID":%q,"part":{"type":"step-finish","reason":%q,"tokens":%s,"cost":%s}}`, session, reason, tokens, cost)
}

func JSONL(lines ...string) []byte { return []byte(strings.Join(lines, "\n")) }
