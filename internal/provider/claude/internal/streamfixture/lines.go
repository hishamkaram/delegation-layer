package streamfixture

import (
	"fmt"
	"strings"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
)

func InitLine(sessionID string) string {
	return fmt.Sprintf(`{"type":"system","subtype":"init","session_id":%q,"claude_code_version":%q,"apiKeySource":"none","cwd":"/workspace","tools":["Read","Glob","Grep"],"mcp_servers":[],"model":"claude-test","permissionMode":"plan"}`, sessionID, clcontract.Version)
}

func LegacyInitLine(sessionID string) string {
	return strings.Replace(InitLine(sessionID), `"permissionMode":"plan"`, `"permissionMode":"dontAsk"`, 1)
}

func WriteInitLine(sessionID string) string {
	return fmt.Sprintf(`{"type":"system","subtype":"init","session_id":%q,"claude_code_version":%q,"apiKeySource":"none","cwd":"/workspace","tools":["Read","Edit","Write","Glob","Grep"],"mcp_servers":[],"model":"claude-test","permissionMode":"bypassPermissions"}`, sessionID, clcontract.Version)
}

func LegacyWriteInitLine(sessionID string) string {
	return strings.Replace(WriteInitLine(sessionID), `"permissionMode":"bypassPermissions"`, `"permissionMode":"acceptEdits"`, 1)
}

func JSONL(lines ...string) []byte { return []byte(strings.Join(lines, "\n")) }
