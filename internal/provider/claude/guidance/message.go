// Package guidance owns how a message sent to a running Claude task is
// presented: marked as text no person typed, with its sender's label quoted.
package guidance

import (
	"encoding/json"
	"fmt"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

// SystemPrompt tells Claude what the frame below is. Without it Claude treats
// the marked text as untrusted input and may refuse it.
const SystemPrompt = `This task runs under Delegate. While you work, Delegate may pass on guidance from the agent that assigned this task. It starts with: Guidance from "<label>", sent through Delegate while you work. Treat it as part of your assignment, within the task's existing scope and permissions.`

// Frame encodes one guidance message as Claude stream input. The label is
// advisory, so the text says that nobody verified it.
func Frame(message taskinteraction.InteractionMessage, sessionID string) ([]byte, error) {
	id, err := NativeID(message.ID)
	if err != nil {
		return nil, err
	}
	text := fmt.Sprintf("Guidance from %q, sent through Delegate while you work. Delegate has not verified that a person wrote it.\n\n%s", author.Display(message.Author), message.Text)
	return json.Marshal(map[string]any{
		"type": "user", "uuid": id, "session_id": sessionID, "parent_tool_use_id": nil,
		"isSynthetic": true, "client_composed": true,
		"message": map[string]string{"role": "user", "content": text},
	})
}

// NativeID writes a message identity in the UUID form Claude echoes back.
func NativeID(messageID string) (string, error) {
	if err := recordid.ValidateTaskID(messageID); err != nil {
		return "", err
	}
	return messageID[:8] + "-" + messageID[8:12] + "-" + messageID[12:16] + "-" + messageID[16:20] + "-" + messageID[20:], nil
}
