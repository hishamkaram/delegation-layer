// Package display shows the session updates of the Agent Client Protocol in the
// common form. It knows no provider: a Dialect holds what differs between them.
package display

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display/field"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// Dialect is what a provider adds to the protocol.
type Dialect struct {
	// Failure shows the error of a reply.
	Failure func(failure providerjson.Value, emit display.Emit) error
	// ExitCode reads the exit code from the fields of a finished tool call.
	ExitCode func(fields map[string]providerjson.Value) (*int, error)
	// Item starts the key of an item. Without it, IDs are used as they are.
	Item func(fields map[string]providerjson.Value) (string, error)
}

// Convert shows one ACP message. Requests and replies carry the conversation
// itself, which the task's journal already shows; a reply is shown only when it
// says what went wrong.
func (d Dialect) Convert(line providerjson.Value, fields map[string]providerjson.Value, emit display.Emit) error {
	if failure, failed := field.Present(fields, "error"); failed {
		return d.Failure(failure, emit)
	}
	method, _, err := field.Text(fields, "method", display.MaxNameBytes)
	if err != nil || method != "session/update" {
		return err
	}
	params, err := field.Object(fields, line, "params", "update")
	if err != nil {
		return err
	}
	value, err := field.Required(params, line, "update")
	if err != nil {
		return err
	}
	return d.update(value, emit)
}

func (d Dialect) update(value providerjson.Value, emit display.Emit) error {
	fields, err := value.Object("sessionUpdate", "_meta", "messageId", "toolCallId", "name", "title", "status", "content", "rawOutput")
	if err != nil {
		return err
	}
	name, err := field.Required(fields, value, "sessionUpdate")
	if err != nil {
		return err
	}
	kind, _, err := display.Head(name, display.MaxNameBytes)
	if err != nil {
		return err
	}
	switch kind {
	case "agent_message_chunk":
		return d.messagePiece(value, fields, emit)
	case "tool_call", "tool_call_update":
		return d.toolUpdate(value, fields, emit)
	case "agent_thought_chunk", "user_message_chunk", "plan", "available_commands_update", "config_option_update", "current_mode_update", "session_info_update", "usage_update":
		// What the agent was given or thought, and its settings, is not what it
		// wrote or ran.
		return nil
	default:
		return display.EmitUnknown(kind, emit)
	}
}

func (d Dialect) messagePiece(value providerjson.Value, fields map[string]providerjson.Value, emit display.Emit) error {
	item, err := d.item(fields)
	if err != nil {
		return err
	}
	// An older provider names no message. Its text then forms one item.
	message, _, err := field.Text(fields, "messageId", field.MaxIdentifierBytes)
	if err != nil {
		return err
	}
	content, err := field.Object(fields, value, "content", "type", "text")
	if err != nil {
		return err
	}
	written, isText := field.Present(content, "text")
	if !isText {
		return nil
	}
	return display.EmitText(written, item+message, display.Append, emit)
}

// toolUpdate shows one step. A provider may send the name only when a tool starts
// and its title only while it runs; an empty one keeps what was shown.
func (d Dialect) toolUpdate(value providerjson.Value, fields map[string]providerjson.Value, emit display.Emit) error {
	item, err := d.item(fields)
	if err != nil {
		return err
	}
	call, err := field.Identifier(fields, value, "toolCallId")
	if err != nil {
		return err
	}
	status, _, err := field.Text(fields, "status", display.MaxNameBytes)
	if err != nil {
		return err
	}
	tool := display.Tool{Item: item + call, Status: ToolStatus(status)}
	if tool.Name, _, err = field.Text(fields, "name", display.MaxNameBytes); err != nil {
		return err
	}
	if tool.Summary, tool.SummaryTruncated, err = field.Text(fields, "title", display.MaxSummaryBytes); err != nil {
		return err
	}
	if tool.Summary == tool.Name {
		tool.Summary = ""
	}
	if tool.Status != display.Running {
		if tool.Output, err = printed(fields); err != nil {
			return err
		}
		if tool.ExitCode, err = d.ExitCode(fields); err != nil {
			return err
		}
	}
	return display.EmitTool(tool, emit)
}

// printed joins the texts that a finished tool gave back.
func printed(fields map[string]providerjson.Value) (*display.ToolOutput, error) {
	content, ok := field.Present(fields, "content")
	if !ok {
		return nil, nil
	}
	var output display.Tail
	err := content.Array(func(block providerjson.Value) error {
		outer, err := block.Object("content")
		if err != nil {
			return err
		}
		inner, ok := field.Present(outer, "content")
		if !ok {
			return nil
		}
		return field.AddText(&output, inner, "text")
	})
	return output.Output(), err
}

// item starts the key of an item, for a provider whose sessions number their own.
func (d Dialect) item(fields map[string]providerjson.Value) (string, error) {
	if d.Item == nil {
		return "", nil
	}
	return d.Item(fields)
}

// ToolStatus reads the state of a tool call.
func ToolStatus(status string) display.Status {
	switch status {
	case "completed":
		return display.Completed
	case "failed", "error":
		return display.Failed
	default:
		return display.Running
	}
}
