package pistream

import (
	"fmt"
	"strings"

	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
)

const (
	Session = "123e4567-e89b-12d3-a456-426614174000"
	Answer  = "pi consumer answer"
)

func Modes() []string { return []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} }

func Message(text string) string {
	return fmt.Sprintf(`{"role":"assistant","content":[{"type":"text","text":%q}],"stopReason":"stop"}`, text)
}

func SessionLine(id string) string {
	return fmt.Sprintf(`{"type":"session","version":3,"id":%q,"cwd":"/workspace"}`, id)
}

// Cycle is one complete successful agent cycle.
func Cycle(answer string) []string {
	message := Message(answer)
	return []string{
		`{"type":"agent_start"}`,
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, message),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, message),
		fmt.Sprintf(`{"type":"agent_end","willRetry":false,"messages":[%s]}`, message),
	}
}

// RetryCycles is a failed cycle, a native retry, and a final cycle
// whose tool turn carries the supplied auto_retry_end payload. The existing
// retry ordering is preserved so evaluation reaches the failure policy.
func RetryCycles(answer, retryEnd string) []string {
	failed := `{"role":"assistant","content":[{"type":"thinking"}],"stopReason":"error","errorMessage":"retryable provider error"}`
	tool := `{"role":"assistant","content":[{"type":"toolCall","id":"call-retry","name":"read","arguments":{}}],"stopReason":"toolUse"}`
	final := Message(answer)
	return []string{
		`{"type":"agent_start"}`,
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, failed),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, failed),
		fmt.Sprintf(`{"type":"agent_end","willRetry":true,"messages":[%s]}`, failed),
		`{"type":"auto_retry_start","attempt":1,"maxAttempts":3,"delayMs":2000,"errorMessage":"retryable provider error"}`,
		`{"type":"agent_start"}`,
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, tool),
		retryEnd,
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[{}]}`, tool),
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, final),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, final),
		fmt.Sprintf(`{"type":"agent_end","willRetry":false,"messages":[%s,%s]}`, tool, final),
	}
}

func Stream(lines ...[]string) string {
	var all []string
	for _, group := range lines {
		all = append(all, group...)
	}
	return strings.Join(all, "\n") + "\n"
}
