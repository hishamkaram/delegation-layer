package display

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display/field"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// notification converts one line of codex app-server. Replies and requests
// carry the conversation itself, which the task's journal already shows. The
// many notifications about the account, hooks and usage are not the agent's
// work; they stay available as native output.
func notification(line providerjson.Value, emit display.Emit) error {
	fields, err := line.Object("id", "method", "params")
	if err != nil {
		return err
	}
	name, ok := field.Present(fields, "method")
	if _, conversation := fields["id"]; conversation || !ok {
		return nil
	}
	method, _, err := display.Head(name, display.MaxNameBytes)
	if err != nil {
		return err
	}
	convert, ok := notifications[method]
	if !ok {
		return nil
	}
	params, err := field.Required(fields, line, "params")
	if err != nil {
		return err
	}
	return convert(params, emit)
}

var notifications = map[string]func(providerjson.Value, display.Emit) error{
	"item/started":            func(params providerjson.Value, emit display.Emit) error { return threadItem(params, false, emit) },
	"item/completed":          func(params providerjson.Value, emit display.Emit) error { return threadItem(params, true, emit) },
	"item/agentMessage/delta": messagePiece,
	"turn/plan/updated":       planUpdate,
	"turn/completed":          turnEnd,
	"error": func(params providerjson.Value, emit display.Emit) error {
		return objectNotice(params, "error", emit)
	},
	"warning":           warning("message"),
	"configWarning":     warning("summary"),
	"deprecationNotice": warning("summary"),
}

func threadItem(params providerjson.Value, ended bool, emit display.Emit) error {
	fields, err := params.Object("threadId", "turnId", "item")
	if err != nil {
		return err
	}
	turn, err := turnKey(fields, params)
	if err != nil {
		return err
	}
	value, err := field.Required(fields, params, "item")
	if err != nil {
		return err
	}
	return convertItem(value, turn, ended, emit)
}

func messagePiece(params providerjson.Value, emit display.Emit) error {
	fields, err := params.Object("threadId", "turnId", "itemId", "delta")
	if err != nil {
		return err
	}
	turn, err := turnKey(fields, params)
	if err != nil {
		return err
	}
	id, err := field.Identifier(fields, params, "itemId")
	if err != nil {
		return err
	}
	delta, err := field.Required(fields, params, "delta")
	if err != nil {
		return err
	}
	return display.EmitText(delta, turn+id, display.Append, emit)
}

func planUpdate(params providerjson.Value, emit display.Emit) error {
	fields, err := params.Object("threadId", "turnId", "plan")
	if err != nil {
		return err
	}
	turn, err := turnKey(fields, params)
	if err != nil {
		return err
	}
	steps, err := field.Required(fields, params, "plan")
	if err != nil {
		return err
	}
	tool := display.Tool{Item: turn + "plan", Name: planName, Status: display.Running}
	if tool.Summary, tool.SummaryTruncated, err = planSummary(steps, "step"); err != nil {
		return err
	}
	return display.EmitTool(tool, emit)
}

// turnEnd shows why a turn failed. A turn that went well has nothing to add.
func turnEnd(params providerjson.Value, emit display.Emit) error {
	fields, err := params.Object("turn")
	if err != nil {
		return err
	}
	turn, err := field.Required(fields, params, "turn")
	if err != nil {
		return err
	}
	fields, err = turn.Object("error")
	if err != nil {
		return err
	}
	if _, failed := field.Present(fields, "error"); !failed {
		return nil
	}
	return nestedNotice(fields, turn, "error", emit)
}

func warning(name string) func(providerjson.Value, display.Emit) error {
	return func(params providerjson.Value, emit display.Emit) error {
		fields, err := params.Object(name)
		if err != nil {
			return err
		}
		return field.Notice(display.Warning, fields, params, name, emit)
	}
}

// turnKey starts the item key. Codex numbers items per turn and can run several
// threads, so an item ID alone does not name one item.
func turnKey(fields map[string]providerjson.Value, params providerjson.Value) (string, error) {
	thread, err := field.Identifier(fields, params, "threadId")
	if err != nil {
		return "", err
	}
	turn, err := field.Identifier(fields, params, "turnId")
	if err != nil {
		return "", err
	}
	return thread + "/" + turn + "/", nil
}
