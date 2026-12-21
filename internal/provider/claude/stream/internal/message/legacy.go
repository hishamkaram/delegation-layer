package message

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	cllegacy "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/legacywire"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/streamfield"
)

func ValidateLegacy(fields map[string]json.RawMessage, eventType, mode string, strict bool) error {
	rawMessage, exists := fields["message"]
	if !exists || bytes.Equal(bytes.TrimSpace(rawMessage), []byte("null")) {
		return nil
	}
	var message map[string]json.RawMessage
	if err := json.Unmarshal(rawMessage, &message); err != nil || message == nil {
		return fmt.Errorf("%s message is not an object", eventType)
	}
	rawContent, exists := message["content"]
	if !exists || bytes.Equal(bytes.TrimSpace(rawContent), []byte("null")) {
		return nil
	}
	var blocks []json.RawMessage
	if err := json.Unmarshal(rawContent, &blocks); err != nil || blocks == nil {
		return fmt.Errorf("%s message content is not an array", eventType)
	}
	for _, rawBlock := range blocks {
		if err := validateContentBlockWithPolicy(rawBlock, eventType, mode, strict); err != nil {
			return err
		}
	}
	return nil
}

func validateContentBlockWithPolicy(rawBlock json.RawMessage, eventType, mode string, strict bool) error {
	var block map[string]json.RawMessage
	if err := json.Unmarshal(rawBlock, &block); err != nil || block == nil {
		return fmt.Errorf("%s message content block is not an object", eventType)
	}
	kind, err := cllegacy.RequiredString(block, "type")
	if err != nil || kind == "" {
		return fmt.Errorf("%s message content block type is invalid", eventType)
	}
	return validateContentBlockKindWithPolicy(block, kind, eventType, mode, strict)
}

func validateContentBlockKindWithPolicy(block map[string]json.RawMessage, kind, eventType, mode string, strict bool) error {
	switch kind {
	case "text":
		return validateTextBlock(block, eventType)
	case "thinking":
		return validateThinkingBlock(block, eventType)
	case "redacted_thinking":
		return validateRedactedThinkingBlock(block, eventType)
	case "tool_use":
		return validateToolUseBlockWithPolicy(block, eventType, mode, strict)
	case "tool_result":
		return validateToolResultBlock(block, eventType)
	default:
		return fmt.Errorf("unknown %s message content block type %q", eventType, kind)
	}
}

func validateTextBlock(block map[string]json.RawMessage, eventType string) error {
	if err := requireContentString(block, "text"); err != nil {
		return fmt.Errorf("%s text block: %w", eventType, err)
	}
	return nil
}

func validateThinkingBlock(block map[string]json.RawMessage, eventType string) error {
	if err := requireContentString(block, "thinking"); err != nil {
		return fmt.Errorf("%s thinking block: %w", eventType, err)
	}
	return nil
}

func validateRedactedThinkingBlock(block map[string]json.RawMessage, eventType string) error {
	if hasContentString(block, "data") || hasContentString(block, "text") || hasContentString(block, "thinking") {
		return nil
	}
	return fmt.Errorf("%s redacted thinking block has no data", eventType)
}

func validateToolUseBlockWithPolicy(block map[string]json.RawMessage, eventType, mode string, strict bool) error {
	id, idErr := cllegacy.RequiredString(block, "id")
	name, nameErr := cllegacy.RequiredString(block, "name")
	if idErr != nil || !streamfield.ValidText(id) {
		return fmt.Errorf("%s tool_use id is invalid", eventType)
	}
	if nameErr != nil || !streamfield.ValidText(name) {
		return fmt.Errorf("%s tool_use name is invalid", eventType)
	}
	if strict && !allowedToolNameForMode(name, mode) {
		return fmt.Errorf("%s emitted unsupported tool_use %q", eventType, name)
	}
	if err := requireObject(block, "input"); err != nil {
		return fmt.Errorf("%s tool_use input: %w", eventType, err)
	}
	return nil
}

func validateToolResultBlock(block map[string]json.RawMessage, eventType string) error {
	toolUseID, err := cllegacy.RequiredString(block, "tool_use_id")
	if err != nil || !streamfield.ValidText(toolUseID) {
		return fmt.Errorf("%s tool_result id is invalid", eventType)
	}
	if err := validateToolResultErrorFlag(block); err != nil {
		return fmt.Errorf("%s tool_result is_error is not a boolean", eventType)
	}
	if rawContent, exists := block["content"]; exists && !validToolResultContent(rawContent) {
		return fmt.Errorf("%s tool_result content has an invalid shape", eventType)
	}
	return nil
}

func validateToolResultErrorFlag(block map[string]json.RawMessage) error {
	rawError, exists := block["is_error"]
	if !exists {
		return nil
	}
	_, err := cllegacy.RequiredBool(map[string]json.RawMessage{"is_error": rawError}, "is_error")
	return err
}

func allowedToolNameForMode(name, mode string) bool {
	switch name {
	case "Read", "Glob", "Grep", "EndConversation":
		return true
	case "Edit", "Write":
		return mode == clcontract.WorkspaceWriteMode
	default:
		return false
	}
}

func requireContentString(fields map[string]json.RawMessage, name string) error {
	if _, err := cllegacy.RequiredString(fields, name); err != nil {
		return errors.New(name + " is not a string")
	}
	return nil
}

func hasContentString(fields map[string]json.RawMessage, name string) bool {
	raw, exists := fields[name]
	if !exists {
		return false
	}
	_, err := cllegacy.DecodeString(raw)
	return err == nil
}

func requireObject(fields map[string]json.RawMessage, name string) error {
	raw, exists := fields[name]
	if !exists || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return errors.New(name + " is not an object")
	}
	var value map[string]json.RawMessage
	if err := json.Unmarshal(raw, &value); err != nil || value == nil {
		return errors.New(name + " is not an object")
	}
	return nil
}

func validToolResultContent(raw json.RawMessage) bool {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return true
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return false
	}
	switch value.(type) {
	case string, []any, map[string]any:
		return true
	default:
		return false
	}
}
