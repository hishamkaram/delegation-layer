package display

import (
	acpdisplay "github.com/hishamkaram/delegation-layer/internal/provider/acp/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display/field"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// event converts one line of opencode run --format json. OpenCode prints a part
// once, when it is finished.
func event(line providerjson.Value, fields map[string]providerjson.Value, emit display.Emit) error {
	name, err := field.Required(fields, line, "type")
	if err != nil {
		return err
	}
	kind, _, err := display.Head(name, display.MaxNameBytes)
	if err != nil {
		return err
	}
	switch kind {
	case "text":
		part, err := field.Object(fields, line, "part", "id", "text")
		if err != nil {
			return err
		}
		item, _, err := field.Text(part, "id", field.MaxIdentifierBytes)
		if err != nil {
			return err
		}
		written, err := field.Required(part, line, "text")
		if err != nil {
			return err
		}
		// Without an ID every text would replace the one before it.
		mode := display.Replace
		if item == "" {
			mode = display.Append
		}
		return display.EmitText(written, item, mode, emit)
	case "tool_use":
		return finishedTool(line, fields, emit)
	case "error":
		failure, err := field.Required(fields, line, "error")
		if err != nil {
			return err
		}
		return failureNotice(failure, emit)
	case "step_start", "step_finish", "reasoning":
		return nil
	default:
		return display.EmitUnknown(kind, emit)
	}
}

func finishedTool(line providerjson.Value, fields map[string]providerjson.Value, emit display.Emit) error {
	part, err := field.Object(fields, line, "part", "id", "callID", "tool", "state")
	if err != nil {
		return err
	}
	state, err := field.Object(part, line, "state", "status", "title", "input", "output", "error", "metadata")
	if err != nil {
		return err
	}
	status, _, err := field.Text(state, "status", display.MaxNameBytes)
	if err != nil {
		return err
	}
	tool := display.Tool{Status: acpdisplay.ToolStatus(status)}
	if tool.Item, err = finishedItem(part); err != nil {
		return err
	}
	if tool.Name, _, err = field.Text(part, "tool", display.MaxNameBytes); err != nil {
		return err
	}
	if tool.Summary, tool.SummaryTruncated, err = finishedSummary(state, tool.Name); err != nil {
		return err
	}
	if tool.Status != display.Running {
		if tool.Output, err = finishedOutput(state); err != nil {
			return err
		}
		if tool.ExitCode, err = finishedExitCode(state); err != nil {
			return err
		}
	}
	return display.EmitTool(tool, emit)
}

// finishedItem is the tool's own ID. OpenCode 1 calls it callID, and id is the
// part's.
func finishedItem(part map[string]providerjson.Value) (string, error) {
	call, _, err := field.Text(part, "callID", field.MaxIdentifierBytes)
	if err != nil || call != "" {
		return call, err
	}
	call, _, err = field.Text(part, "id", field.MaxIdentifierBytes)
	return call, err
}

func finishedOutput(state map[string]providerjson.Value) (*display.ToolOutput, error) {
	var output display.Tail
	for _, name := range []string{"output", "error"} {
		if written, ok := field.Present(state, name); ok {
			if err := output.Add(written); err != nil {
				return nil, err
			}
		}
	}
	return output.Output(), nil
}

// finishedExitCode: OpenCode 2 nests the tool's metadata once more.
func finishedExitCode(state map[string]providerjson.Value) (*int, error) {
	code, err := field.ExitCode(state, "exit", "metadata")
	if err != nil || code != nil {
		return code, err
	}
	return field.ExitCode(state, "exit", "metadata", "metadata")
}

// finishedSummary is the title, or the input when the title only repeats the
// tool's name.
func finishedSummary(state map[string]providerjson.Value, tool string) (string, bool, error) {
	title, truncated, err := field.Text(state, "title", display.MaxSummaryBytes)
	if err != nil || (title != "" && title != tool) {
		return title, truncated, err
	}
	input, ok := field.Present(state, "input")
	if !ok {
		return "", false, nil
	}
	return display.HeadJSON(input, display.MaxSummaryBytes)
}
