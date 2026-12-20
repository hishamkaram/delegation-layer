package pistream

import (
	"fmt"
	"strings"
)

func Success(sessionID, workspace string) []byte {
	message := Message("answer")
	lines := []string{
		fmt.Sprintf(`{"type":"session","version":3,"id":%q,"cwd":%q}`, sessionID, workspace),
		`{"type":"agent_start"}`,
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, message),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, message),
		fmt.Sprintf(`{"type":"agent_end","messages":[%s]}`, message),
	}
	return []byte(strings.Join(lines, "\n"))
}
