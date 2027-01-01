package acp

import (
	"encoding/json"
	"fmt"
	"strconv"
)

const (
	briefID     = "delegate-brief"
	initialized = `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{}}}}}`
	opened      = `{"jsonrpc":"2.0","id":2,"result":{"sessionId":"` + session + `","configOptions":[]}}`
)

func size(text string) string { return strconv.Itoa(len(text)) }

func mustUnmarshal(text string, into any) {
	if err := json.Unmarshal([]byte(text), into); err != nil {
		panic(err)
	}
}

func configured(id int, mode, model, level string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"configOptions":[{"id":"model","currentValue":%q},{"id":"thought_level","currentValue":%q},{"id":"mode","currentValue":%q}]}}`, id, model, level, mode)
}

// refused answers the request with this raw ID with an error.
func refused(id string, code int) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"error":{"code":%d,"message":"private detail"}}`, id, code)
}

func answered(id string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":{"stopReason":"end_turn","usage":{"inputTokens":3,"outputTokens":2}}}`, id)
}

func chunk(message, text string) string {
	quoted, err := json.Marshal(text)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":%s},"messageId":%q}}}`, session, quoted, message)
}

// begunIn holds a conversation up to the brief, then lines.
func begunIn(permission string, lines ...string) []step {
	mode := "accept-edits"
	if permission == readOnly {
		mode = "plan"
	}
	return agy(append([]string{initialized, opened, configured(3, mode, "gemini-4-neon", "high")}, lines...)...)
}

func begun(lines ...string) []step { return begunIn(write, lines...) }
