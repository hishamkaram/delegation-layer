package acpstream

import (
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordedrun"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradeevidence"
)

const Initialize = `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{}}}}}`

// Stream is ACP evidence for one task: the handshake, the opened or
// resumed session naming session, the mode acknowledgement, the principal
// answer, and optionally the terminal prompt response.
func Stream(mode, session string, terminal bool) string {
	lines := []string{
		Initialize,
		fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":%q,"configOptions":[]}}`, session),
		fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"result":{"configOptions":[{"id":"mode","currentValue":%q}]}}`, recordedrun.Agent(mode)),
		fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":%q}}}}`, session, upgradeevidence.Answer),
	}
	if terminal {
		lines = append(lines, `{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`)
	}
	return strings.Join(lines, "\n") + "\n"
}

// ResumedTurn is the request sequence of one resumed turn.
func ResumedTurn() []string {
	return []string{"initialize", "session/resume", "session/set_config_option", "session/prompt"}
}
