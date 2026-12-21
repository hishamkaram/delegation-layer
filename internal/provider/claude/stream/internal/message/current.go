package message

import (
	"fmt"

	answertext "github.com/hishamkaram/delegation-layer/internal/provider/claude/answer"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

func Validate(fields map[string]providerjson.Value, eventType string, advisory bool) error {
	message, ok := fields["message"]
	if !ok || providerjson.IsBoundedNull(message) {
		return nil
	}
	return validateClaudeCurrentMessage(message, eventType, advisory)
}

func validateClaudeCurrentMessage(value providerjson.Value, eventType string, advisory bool) error {
	message, err := value.Object("role", "content")
	if err != nil {
		return fmt.Errorf("%s message is not an object: %w", eventType, err)
	}
	if role, present, roleErr := streamfield.OptionalString(message, "role", 64); roleErr != nil || (present && !streamfield.ValidText(role)) {
		return fmt.Errorf("%s message role is invalid", eventType)
	}
	content, present := message["content"]
	if !present || providerjson.IsBoundedNull(content) {
		return nil
	}
	if err := content.Array(func(block providerjson.Value) error {
		return validateClaudeCurrentContentBlock(block, eventType, advisory)
	}); err != nil {
		return err
	}
	return nil
}

func validateClaudeCurrentContentBlock(value providerjson.Value, eventType string, advisory bool) error {
	fields, err := value.Object("type")
	if err != nil {
		return fmt.Errorf("%s message content block is not an object", eventType)
	}
	kind, err := streamfield.RequiredText(fields, "type", 64)
	if err != nil {
		return fmt.Errorf("%s message content block type is invalid", eventType)
	}
	switch kind {
	case "text":
		return claudeCurrentStringBlock(value, eventType, "text")
	case "thinking":
		return claudeCurrentStringBlock(value, eventType, "thinking")
	case "redacted_thinking":
		return validateClaudeCurrentRedactedBlock(value, eventType)
	case "tool_use":
		return validateClaudeCurrentToolUse(value, eventType)
	case "tool_result":
		return validateClaudeCurrentToolResult(value, eventType)
	default:
		if advisory {
			return nil
		}
		return fmt.Errorf("unknown %s message content block type %q", eventType, kind)
	}
}

func claudeCurrentStringBlock(value providerjson.Value, eventType, name string) error {
	fields, err := value.Object(name)
	if err != nil {
		return fmt.Errorf("%s %s block: %w", eventType, name, err)
	}
	text, ok := fields[name]
	if !ok {
		return fmt.Errorf("%s %s block: %s is missing", eventType, name, name)
	}
	summary, err := answertext.Summarize(text, false)
	if err != nil || summary.HasNUL() {
		return fmt.Errorf("%s %s block: %s is invalid", eventType, name, name)
	}
	return nil
}

func validateClaudeCurrentRedactedBlock(value providerjson.Value, eventType string) error {
	fields, err := value.Object("data", "text", "thinking")
	if err != nil {
		return fmt.Errorf("%s redacted_thinking block: %w", eventType, err)
	}
	for _, name := range []string{"data", "text", "thinking"} {
		if raw, present := fields[name]; present {
			summary, summaryErr := answertext.Summarize(raw, false)
			if summaryErr != nil || summary.HasNUL() {
				return fmt.Errorf("%s redacted_thinking block has invalid %s", eventType, name)
			}
			return nil
		}
	}
	return fmt.Errorf("%s redacted_thinking block has no data", eventType)
}

func validateClaudeCurrentToolUse(value providerjson.Value, eventType string) error {
	fields, err := value.Object("id", "name", "input")
	if err != nil {
		return fmt.Errorf("%s tool_use: %w", eventType, err)
	}
	if id, err := streamfield.RequiredText(fields, "id", 1024); err != nil || !streamfield.ValidText(id) {
		return fmt.Errorf("%s tool_use id is invalid", eventType)
	}
	if name, err := streamfield.RequiredText(fields, "name", 256); err != nil || !streamfield.ValidText(name) {
		return fmt.Errorf("%s tool_use name is invalid", eventType)
	}
	input, ok := fields["input"]
	if !ok || providerjson.IsBoundedNull(input) {
		return fmt.Errorf("%s tool_use input is not an object", eventType)
	}
	if _, err := input.Object(); err != nil {
		return fmt.Errorf("%s tool_use input: %w", eventType, err)
	}
	return nil
}

func validateClaudeCurrentToolResult(value providerjson.Value, eventType string) error {
	fields, err := value.Object("tool_use_id", "is_error", "content")
	if err != nil {
		return fmt.Errorf("%s tool_result: %w", eventType, err)
	}
	if _, err := streamfield.RequiredText(fields, "tool_use_id", 1024); err != nil {
		return fmt.Errorf("%s tool_result id is invalid", eventType)
	}
	if rawError, present := fields["is_error"]; present {
		if _, err := streamfield.RequiredBool(fields, "is_error"); err != nil || providerjson.IsBoundedNull(rawError) {
			return fmt.Errorf("%s tool_result is_error is not a boolean", eventType)
		}
	}
	if content, present := fields["content"]; present {
		if err := content.Validate(); err != nil {
			return fmt.Errorf("%s tool_result content has an invalid shape", eventType)
		}
	}
	return nil
}
