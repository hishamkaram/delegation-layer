package display

import (
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display/field"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
)

const planName = "todo_list"

// item is one Codex thread item. codex exec and the app server send the same
// items with different spelling: command_execution and commandExecution.
type item struct {
	key    string
	value  providerjson.Value
	fields map[string]providerjson.Value
	ended  bool
}

// itemFields are the fields of any item that are shown, in both spellings.
var itemFields = []string{
	"id", "type", "status", "text", "message", "command", "aggregated_output", "aggregatedOutput", "exit_code", "exitCode",
	"changes", "server", "tool", "arguments", "result", "error", "contentItems", "prompt", "query", "items", "kind",
}

func convertItem(value providerjson.Value, turn string, ended bool, emit display.Emit) error {
	fields, err := value.Object(itemFields...)
	if err != nil {
		return err
	}
	kind, err := field.Required(fields, value, "type")
	if err != nil {
		return err
	}
	name, _, err := display.Head(kind, display.MaxNameBytes)
	if err != nil {
		return err
	}
	id, err := field.Identifier(fields, value, "id")
	if err != nil {
		return err
	}
	convert, known := items[name]
	if !known {
		return display.EmitUnknown(name, emit)
	}
	return convert(item{key: turn + id, value: value, fields: fields, ended: ended}, emit)
}

type itemConverter func(item, display.Emit) error

var items = map[string]itemConverter{
	"agent_message": message, "agentMessage": message, "plan": message,
	"command_execution": command, "commandExecution": command,
	"file_change": fileChange, "fileChange": fileChange,
	"mcp_tool_call": serverTool, "mcpToolCall": serverTool,
	"tool_call": namedTool, "dynamicToolCall": namedTool,
	"collab_tool_call": namedTool, "collabAgentToolCall": namedTool,
	"web_search": webSearch, "webSearch": webSearch,
	"todo_list": todoList,
	"error":     itemWarning,
	// These have no more to show than that they happened.
	"sub_agent_activity": step("sub_agent"), "subAgentActivity": step("sub_agent"),
	"imageView": step("view_image"), "imageGeneration": step("image_generation"),
	"sleep": step("sleep"), "contextCompaction": step("context_compaction"),
	"enteredReviewMode": step("review"), "exitedReviewMode": step("review"),
	// What the agent was given or thought is not what it wrote or ran.
	"reasoning": nativeOnly, "hook_prompt": nativeOnly, "hookPrompt": nativeOnly,
	"function_call_output": nativeOnly, "functionCallOutput": nativeOnly, "userMessage": nativeOnly,
}

func nativeOnly(item, display.Emit) error { return nil }

// message waits for the end: a message that starts is still empty.
func message(i item, emit display.Emit) error {
	if !i.ended {
		return nil
	}
	written, err := field.Required(i.fields, i.value, "text")
	if err != nil {
		return err
	}
	return display.EmitText(written, i.key, display.Replace, emit)
}

// itemWarning: Codex calls these items errors and defines them as not fatal.
func itemWarning(i item, emit display.Emit) error {
	return notice(display.Warning, i.fields, i.value, "message", emit)
}

func command(i item, emit display.Emit) error {
	tool, err := i.tool("command", "command")
	if err != nil {
		return err
	}
	if tool.ExitCode, err = i.exitCode(); err != nil {
		return err
	}
	if i.ended {
		var output display.Tail
		for _, name := range []string{"aggregated_output", "aggregatedOutput"} {
			if printed, ok := field.Present(i.fields, name); ok {
				if err = output.Add(printed); err != nil {
					return err
				}
			}
		}
		tool.Output = output.Output()
	}
	return display.EmitTool(tool, emit)
}

func (i item) exitCode() (*int, error) {
	for _, name := range []string{"exit_code", "exitCode"} {
		value, ok := field.Present(i.fields, name)
		if !ok {
			continue
		}
		raw, err := value.Raw(32)
		if err != nil {
			return nil, err
		}
		code, err := strconv.Atoi(string(raw))
		if err != nil {
			return nil, &fieldfault.FieldError{Code: "invalid_number", Offset: value.Start, Field: name}
		}
		return &code, nil
	}
	return nil, nil
}

func fileChange(i item, emit display.Emit) error {
	tool, err := i.tool("file_change", "")
	if err != nil {
		return err
	}
	if changes, ok := field.Present(i.fields, "changes"); ok {
		if tool.Summary, tool.SummaryTruncated, err = changeSummary(changes); err != nil {
			return err
		}
	}
	return display.EmitTool(tool, emit)
}

func serverTool(i item, emit display.Emit) error {
	server, _, err := field.Text(i.fields, "server", display.MaxNameBytes/2-1)
	if err != nil {
		return err
	}
	name, _, err := field.Text(i.fields, "tool", display.MaxNameBytes/2)
	if err != nil {
		return err
	}
	tool, err := i.tool(server+"."+name, "")
	if err != nil {
		return err
	}
	if arguments, ok := field.Present(i.fields, "arguments"); ok {
		if tool.Summary, tool.SummaryTruncated, err = display.HeadJSON(arguments, display.MaxSummaryBytes); err != nil {
			return err
		}
	}
	if i.ended {
		if tool.Output, err = i.returned(); err != nil {
			return err
		}
	}
	return display.EmitTool(tool, emit)
}

// returned joins the texts that a server tool gave back or failed with.
func (i item) returned() (*display.ToolOutput, error) {
	var output display.Tail
	if failure, ok := field.Present(i.fields, "error"); ok {
		if err := addTexts(&output, failure, "message"); err != nil {
			return nil, err
		}
	}
	if result, ok := field.Present(i.fields, "result"); ok {
		fields, err := result.Object("content")
		if err != nil {
			return nil, err
		}
		if content, sent := field.Present(fields, "content"); sent {
			if err = addContent(&output, content); err != nil {
				return nil, err
			}
		}
	}
	return output.Output(), nil
}

func addContent(output *display.Tail, content providerjson.Value) error {
	return content.Array(func(block providerjson.Value) error { return addTexts(output, block, "text") })
}

func addTexts(output *display.Tail, object providerjson.Value, name string) error {
	fields, err := object.Object(name)
	if err != nil {
		return err
	}
	if written, ok := field.Present(fields, name); ok {
		return output.Add(written)
	}
	return nil
}

func namedTool(i item, emit display.Emit) error {
	name, _, err := field.Text(i.fields, "tool", display.MaxNameBytes)
	if err != nil {
		return err
	}
	tool, err := i.tool(name, "prompt")
	if err != nil {
		return err
	}
	if content, ok := field.Present(i.fields, "contentItems"); ok && i.ended {
		var output display.Tail
		if err = addContent(&output, content); err != nil {
			return err
		}
		tool.Output = output.Output()
	}
	return display.EmitTool(tool, emit)
}

func webSearch(i item, emit display.Emit) error {
	tool, err := i.tool("web_search", "query")
	if err != nil {
		return err
	}
	return display.EmitTool(tool, emit)
}

func todoList(i item, emit display.Emit) error {
	tool, err := i.tool(planName, "")
	if err != nil {
		return err
	}
	steps, err := field.Required(i.fields, i.value, "items")
	if err != nil {
		return err
	}
	if tool.Summary, tool.SummaryTruncated, err = planSummary(steps, "text"); err != nil {
		return err
	}
	return display.EmitTool(tool, emit)
}

func step(name string) itemConverter {
	return func(i item, emit display.Emit) error {
		tool, err := i.tool(name, "kind")
		if err != nil {
			return err
		}
		return display.EmitTool(tool, emit)
	}
}

// tool fills what every tool has. summary names the string field to show.
func (i item) tool(name, summary string) (display.Tool, error) {
	tool := display.Tool{Item: i.key, Name: name}
	reported, _, err := field.Text(i.fields, "status", display.MaxNameBytes)
	if err != nil {
		return tool, err
	}
	tool.Status = i.status(reported)
	tool.Summary, tool.SummaryTruncated, err = field.Text(i.fields, summary, display.MaxSummaryBytes)
	return tool, err
}

// status trusts the end of an item over a status that says it still runs.
func (i item) status(reported string) display.Status {
	if !i.ended {
		return display.Running
	}
	switch status := display.Status(reported); status {
	case display.Completed, display.Failed, display.Declined, display.Interrupted:
		return status
	case display.Running, display.Ended:
	}
	return display.Ended
}

func changeSummary(changes providerjson.Value) (string, bool, error) {
	var lines summaryLines
	err := changes.Array(func(change providerjson.Value) error {
		fields, err := change.Object("path", "kind")
		if err != nil {
			return err
		}
		path, _, err := field.Text(fields, "path", display.MaxSummaryBytes)
		if err != nil {
			return err
		}
		kind, err := changeKind(fields)
		if err != nil {
			return err
		}
		lines.add(kind + " " + path)
		return nil
	})
	shown, truncated := lines.join()
	return shown, truncated, err
}

// changeKind reads "add" from codex exec and {"type":"add"} from the app server.
func changeKind(fields map[string]providerjson.Value) (string, error) {
	kind, ok := field.Present(fields, "kind")
	if !ok {
		return "change", nil
	}
	if isName, err := field.IsString(kind); err != nil || isName {
		name, _, readErr := display.Head(kind, field.MaxIdentifierBytes)
		return name, readErr
	}
	nested, err := kind.Object("type")
	if err != nil {
		return "", err
	}
	name, _, err := field.Text(nested, "type", field.MaxIdentifierBytes)
	return name, err
}

// planSummary marks each step as done, being done or still open.
func planSummary(steps providerjson.Value, textField string) (string, bool, error) {
	var lines summaryLines
	err := steps.Array(func(value providerjson.Value) error {
		fields, err := value.Object(textField, "completed", "status")
		if err != nil {
			return err
		}
		words, _, err := field.Text(fields, textField, display.MaxSummaryBytes)
		if err != nil {
			return err
		}
		mark, err := stepMark(fields)
		if err != nil {
			return err
		}
		lines.add(mark + " " + words)
		return nil
	})
	shown, truncated := lines.join()
	return shown, truncated, err
}

func stepMark(fields map[string]providerjson.Value) (string, error) {
	if done, ok := field.Present(fields, "completed"); ok {
		raw, err := done.Raw(8)
		if err != nil {
			return "", err
		}
		if string(raw) == "true" {
			return "[x]", nil
		}
		return "[ ]", nil
	}
	status, _, err := field.Text(fields, "status", field.MaxIdentifierBytes)
	switch status {
	case "completed":
		return "[x]", err
	case "inProgress":
		return "[>]", err
	default:
		return "[ ]", err
	}
}

// summaryLines keeps no more of a long list than a summary can show.
type summaryLines struct{ kept strings.Builder }

func (s *summaryLines) add(line string) {
	if s.kept.Len() > display.MaxSummaryBytes {
		return
	}
	if s.kept.Len() > 0 {
		s.kept.WriteByte('\n')
	}
	s.kept.WriteString(line)
}

func (s *summaryLines) join() (string, bool) {
	return display.Shorten(s.kept.String(), display.MaxSummaryBytes)
}
