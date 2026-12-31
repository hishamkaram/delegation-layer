package display

import (
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display/field"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// summaryFields names the input that says best what a built-in tool does. The
// input of any other tool is shown as it is.
var summaryFields = map[string]string{
	"Bash": "command", "Read": "file_path", "Write": "file_path", "Edit": "file_path", "NotebookEdit": "notebook_path",
	"Glob": "pattern", "Grep": "pattern", "WebFetch": "url", "WebSearch": "query", "Agent": "description", "Task": "description",
}

func assistant(line providerjson.Value, emit display.Emit) error {
	fields, err := line.Object("message", "parent_tool_use_id", "uuid", "error")
	if err != nil {
		return err
	}
	agent, err := agentKey(fields)
	if err != nil {
		return err
	}
	event, err := field.Identifier(fields, line, "uuid")
	if err != nil {
		return err
	}
	content, err := messageContent(fields, line)
	if err != nil {
		return err
	}
	_, failed := field.Present(fields, "error")
	index := 0
	return content.Array(func(value providerjson.Value) error {
		item := agent + event + "/" + strconv.Itoa(index)
		index++
		return block(value, agent, item, failed, emit)
	})
}

// block converts one part of an assistant message. A message with an error is
// written by Claude Code in the agent's place, so its text is a notice.
func block(value providerjson.Value, agent, item string, failed bool, emit display.Emit) error {
	fields, err := value.Object("type", "text", "id", "name", "input")
	if err != nil {
		return err
	}
	kind, err := blockType(fields, value)
	if err != nil {
		return err
	}
	switch kind {
	case "text":
		written, err := field.Required(fields, value, "text")
		if err != nil {
			return err
		}
		if failed {
			return display.EmitNotice(display.Error, written, emit)
		}
		return display.EmitText(written, item, display.Replace, emit)
	case "tool_use", "server_tool_use":
		return toolUse(fields, value, agent, emit)
	case "thinking", "redacted_thinking":
		return nil
	default:
		return display.EmitUnknown(kind, emit)
	}
}

func toolUse(fields map[string]providerjson.Value, value providerjson.Value, agent string, emit display.Emit) error {
	id, err := field.Identifier(fields, value, "id")
	if err != nil {
		return err
	}
	name, err := field.Required(fields, value, "name")
	if err != nil {
		return err
	}
	tool := display.Tool{Item: agent + id, Status: display.Running}
	if tool.Name, _, err = display.Head(name, display.MaxNameBytes); err != nil {
		return err
	}
	if tool.Summary, tool.SummaryTruncated, err = summary(fields, tool.Name); err != nil {
		return err
	}
	return display.EmitTool(tool, emit)
}

func summary(fields map[string]providerjson.Value, tool string) (string, bool, error) {
	input, ok := field.Present(fields, "input")
	if !ok {
		return "", false, nil
	}
	if name, known := summaryFields[tool]; known {
		selected, err := input.Object(name)
		if err != nil {
			return "", false, err
		}
		return field.Text(selected, name, display.MaxSummaryBytes)
	}
	return display.HeadJSON(input, display.MaxSummaryBytes)
}

// toolResults converts the tool results that Claude reports as a user message.
// What else such a message holds was given to the agent, not made by it.
func toolResults(line providerjson.Value, emit display.Emit) error {
	fields, err := line.Object("message", "parent_tool_use_id")
	if err != nil {
		return err
	}
	agent, err := agentKey(fields)
	if err != nil {
		return err
	}
	content, err := messageContent(fields, line)
	if err != nil {
		return err
	}
	if text, err := field.IsString(content); err != nil || text {
		return err
	}
	return content.Array(func(value providerjson.Value) error {
		fields, err := value.Object("type", "tool_use_id", "content", "is_error")
		if err != nil {
			return err
		}
		if kind, err := blockType(fields, value); err != nil || kind != "tool_result" {
			return err
		}
		return toolResult(fields, value, agent, emit)
	})
}

// toolResult ends a tool. Claude names a tool only when it starts, so Name and
// Summary stay empty.
func toolResult(fields map[string]providerjson.Value, value providerjson.Value, agent string, emit display.Emit) error {
	id, err := field.Identifier(fields, value, "tool_use_id")
	if err != nil {
		return err
	}
	tool := display.Tool{Item: agent + id, Status: display.Completed}
	if flag, ok := field.Present(fields, "is_error"); ok {
		raw, rawErr := flag.Raw(len("false"))
		if rawErr != nil {
			return rawErr
		}
		if string(raw) == "true" {
			tool.Status = display.Failed
		}
	}
	if tool.Output, err = returned(fields); err != nil {
		return err
	}
	return display.EmitTool(tool, emit)
}

// returned joins the texts of a result, which is one string or a list of blocks.
func returned(fields map[string]providerjson.Value) (*display.ToolOutput, error) {
	var output display.Tail
	content, ok := field.Present(fields, "content")
	if !ok {
		return output.Output(), nil
	}
	text, err := field.IsString(content)
	if err != nil {
		return nil, err
	}
	if text {
		err = output.Add(content)
		return output.Output(), err
	}
	err = content.Array(func(value providerjson.Value) error {
		block, blockErr := value.Object("text")
		if blockErr != nil {
			return blockErr
		}
		if written, ok := field.Present(block, "text"); ok {
			return output.Add(written)
		}
		return nil
	})
	return output.Output(), err
}

func messageContent(fields map[string]providerjson.Value, line providerjson.Value) (providerjson.Value, error) {
	message, err := field.Required(fields, line, "message")
	if err != nil {
		return message, err
	}
	nested, err := message.Object("content")
	if err != nil {
		return message, err
	}
	return field.Required(nested, message, "content")
}

func blockType(fields map[string]providerjson.Value, value providerjson.Value) (string, error) {
	kind, err := field.Required(fields, value, "type")
	if err != nil {
		return "", err
	}
	name, _, err := display.Head(kind, display.MaxNameBytes)
	return name, err
}

// agentKey starts the item key. A nested agent's work is keyed by the tool call
// that started it, so it never replaces the main agent's.
func agentKey(fields map[string]providerjson.Value) (string, error) {
	if _, nested := field.Present(fields, "parent_tool_use_id"); !nested {
		return "", nil
	}
	parent, err := fields["parent_tool_use_id"].String(field.MaxIdentifierBytes)
	return parent + "/", err
}
