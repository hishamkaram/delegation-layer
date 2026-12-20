package stream

import (
	"encoding/json"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/provider/claude/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

func (p *claudeInteraction) resolveToolResults(fields map[string]json.RawMessage) ([]taskinteraction.InteractionEvent, error) {
	var message struct {
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(fields["message"], &message); err != nil {
		return nil, err
	}
	if len(message.Content) == 0 || message.Content[0] != '[' {
		return nil, nil
	}
	var blocks []struct {
		Type      string `json:"type"`
		ToolUseID string `json:"tool_use_id"`
		IsError   bool   `json:"is_error"`
	}
	if err := json.Unmarshal(message.Content, &blocks); err != nil {
		return nil, err
	}
	var events []taskinteraction.InteractionEvent
	for _, block := range blocks {
		if block.Type != "tool_result" {
			continue
		}
		for id, pending := range p.pending {
			if pending.toolUseID != block.ToolUseID {
				continue
			}
			if pending.messageID != "" {
				status := "acknowledged"
				if block.IsError {
					status = "rejected"
				}
				events = append(events, taskinteraction.InteractionEvent{Kind: "delivery", Delivery: &taskinteraction.InteractionDelivery{MessageID: pending.messageID, State: status}})
			}
			events = append(events, taskinteraction.InteractionEvent{Kind: "resolved", RequestID: id})
			delete(p.pending, id)
		}
	}
	return events, nil
}

func (p *claudeInteraction) resolveCurrentToolResults(fields map[string]providerjson.Value) ([]taskinteraction.InteractionEvent, error) {
	message, ok := fields["message"]
	if !ok || providerjson.IsBoundedNull(message) {
		return nil, nil
	}
	messageFields, err := message.Object("content")
	if err != nil {
		return nil, err
	}
	content, ok := messageFields["content"]
	if !ok || providerjson.IsBoundedNull(content) {
		return nil, nil
	}
	var events []taskinteraction.InteractionEvent
	if err := content.Array(func(block providerjson.Value) error {
		return p.resolveCurrentToolResultBlock(block, &events)
	}); err != nil {
		return nil, err
	}
	return events, nil
}

func (p *claudeInteraction) resolveCurrentToolResultBlock(block providerjson.Value, events *[]taskinteraction.InteractionEvent) error {
	blockFields, err := block.Object("type", "tool_use_id", "is_error")
	if err != nil {
		return err
	}
	kind, validKind := claudeCurrentToolResultKind(blockFields)
	if !validKind || kind != "tool_result" {
		return nil
	}
	toolUseID, err := streamfield.RequiredText(blockFields, "tool_use_id", 1024)
	if err != nil {
		return err
	}
	isError, err := decodeClaudeCurrentToolResultError(blockFields)
	if err != nil {
		return err
	}
	p.appendCurrentToolResultEvents(toolUseID, isError, events)
	return nil
}

func claudeCurrentToolResultKind(fields map[string]providerjson.Value) (string, bool) {
	kind, err := streamfield.RequiredText(fields, "type", 64)
	return kind, err == nil
}

func decodeClaudeCurrentToolResultError(fields map[string]providerjson.Value) (bool, error) {
	raw, present := fields["is_error"]
	if !present {
		return false, nil
	}
	isError, err := streamfield.RequiredBool(fields, "is_error")
	if err != nil {
		return false, err
	}
	if providerjson.IsBoundedNull(raw) {
		return false, errors.New("tool_result is_error is not a boolean")
	}
	return isError, nil
}

func (p *claudeInteraction) appendCurrentToolResultEvents(toolUseID string, isError bool, events *[]taskinteraction.InteractionEvent) {
	for id, pending := range p.pending {
		if pending.toolUseID != toolUseID {
			continue
		}
		if pending.messageID != "" {
			status := "acknowledged"
			if isError {
				status = "rejected"
			}
			*events = append(*events, taskinteraction.InteractionEvent{Kind: "delivery", Delivery: &taskinteraction.InteractionDelivery{MessageID: pending.messageID, State: status}})
		}
		*events = append(*events, taskinteraction.InteractionEvent{Kind: "resolved", RequestID: id})
		delete(p.pending, id)
	}
}
