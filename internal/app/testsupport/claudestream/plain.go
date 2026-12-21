package claudestream

import (
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/config"
)

func Init(session, mode string) string {
	permission := "plan"
	if mode == config.ModeWorkspaceWrite {
		permission = "bypassPermissions"
	}
	return fmt.Sprintf(`{"type":"system","subtype":"init","session_id":%q,"claude_code_version":"fixture","apiKeySource":"none","cwd":"/workspace","tools":["Read"],"mcp_servers":[],"model":"fixture","permissionMode":%q}`, session, permission)
}

func Result(session, text, attribution string) string {
	return fmt.Sprintf(`{"type":"result","subtype":"success","is_error":false,"result":%q,"stop_reason":"end_turn","session_id":%q,"terminal_reason":"completed","queued_turn_count":0,"num_turns":1%s}`, text, session, attribution)
}

func Plain(session, mode, answer string) string {
	return strings.Join([]string{Init(session, mode), Result(session, answer, "")}, "\n") + "\n"
}
