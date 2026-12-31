package display

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display/field"
	"github.com/hishamkaram/delegation-layer/internal/provider/pi/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
)

// compactionItem is one item for every compaction, because Pi runs one at a time.
const compactionItem = "compaction"

func toolStart(line providerjson.Value, emit display.Emit) error {
	fields, err := line.Object("toolCallId", "toolName", "args")
	if err != nil {
		return err
	}
	tool, err := namedTool(fields, line, display.Running)
	if err != nil {
		return err
	}
	if arguments, sent := field.Present(fields, "args"); sent {
		if tool.Summary, tool.SummaryTruncated, err = summary(arguments); err != nil {
			return err
		}
	}
	return display.EmitTool(tool, emit)
}

// summary shows a shell command as it is typed and other arguments as sent.
func summary(arguments providerjson.Value) (string, bool, error) {
	if fields, err := arguments.Object("command"); err == nil {
		if command, truncated, err := field.Text(fields, "command", display.MaxSummaryBytes); err == nil && command != "" {
			return command, truncated, nil
		}
	}
	return display.HeadJSON(arguments, display.MaxSummaryBytes)
}

func toolEnd(line providerjson.Value, emit display.Emit) error {
	fields, err := line.Object("toolCallId", "toolName", "result", "isError")
	if err != nil {
		return err
	}
	failed, err := truth(fields, line, "isError")
	if err != nil {
		return err
	}
	status := display.Completed
	if failed {
		status = display.Failed
	}
	tool, err := namedTool(fields, line, status)
	if err != nil {
		return err
	}
	if result, sent := field.Present(fields, "result"); sent {
		if tool.Output, err = printed(result); err != nil {
			return err
		}
	}
	return display.EmitTool(tool, emit)
}

func printed(result providerjson.Value) (*display.ToolOutput, error) {
	fields, err := result.Object("content")
	if err != nil {
		return nil, err
	}
	content, sent := field.Present(fields, "content")
	if !sent {
		return nil, nil
	}
	var output display.Tail
	if err = field.AddContent(&output, content); err != nil {
		return nil, err
	}
	return output.Output(), nil
}

func namedTool(fields map[string]providerjson.Value, line providerjson.Value, status display.Status) (display.Tool, error) {
	id, err := field.Required(fields, line, "toolCallId")
	if err != nil {
		return display.Tool{}, err
	}
	item, _, err := display.Head(id, display.MaxNameBytes)
	if err != nil {
		return display.Tool{}, err
	}
	name, _, err := field.Text(fields, "toolName", display.MaxNameBytes)
	return display.Tool{Item: item, Name: name, Status: status}, err
}

func compactionStart(line providerjson.Value, emit display.Emit) error {
	fields, err := line.Object("reason")
	if err != nil {
		return err
	}
	tool := display.Tool{Item: compactionItem, Name: "context_compaction", Status: display.Running}
	if tool.Summary, tool.SummaryTruncated, err = field.Text(fields, "reason", display.MaxSummaryBytes); err != nil {
		return err
	}
	return display.EmitTool(tool, emit)
}

func compactionEnd(line providerjson.Value, emit display.Emit) error {
	fields, err := line.Object("reason", "aborted", "errorMessage")
	if err != nil {
		return err
	}
	aborted, err := truth(fields, line, "aborted")
	if err != nil {
		return err
	}
	_, failed := field.Present(fields, "errorMessage")
	tool := display.Tool{Item: compactionItem, Name: "context_compaction", Status: display.Completed}
	switch {
	case aborted:
		tool.Status = display.Interrupted
	case failed:
		tool.Status = display.Failed
	}
	if tool.Summary, tool.SummaryTruncated, err = field.Text(fields, "reason", display.MaxSummaryBytes); err != nil {
		return err
	}
	if err = display.EmitTool(tool, emit); err != nil || !failed {
		return err
	}
	return field.Notice(display.Warning, fields, line, "errorMessage", emit)
}

// truth reads a boolean that Pi always writes.
func truth(fields map[string]providerjson.Value, line providerjson.Value, name string) (bool, error) {
	if _, err := field.Required(fields, line, name); err != nil {
		return false, err
	}
	value, err := streamfield.RequiredBool(fields, name)
	if err != nil {
		return false, &fieldfault.FieldError{Code: "invalid_boolean", Offset: line.Start, Field: name}
	}
	return value, nil
}
