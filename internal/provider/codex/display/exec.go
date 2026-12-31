package display

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display/field"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// event converts one line of codex exec --json. Codex sends an item whole when
// it starts, changes or ends, never in pieces.
func event(line providerjson.Value, emit display.Emit) error {
	fields, err := line.Object("type", "item", "message", "error")
	if err != nil {
		return err
	}
	name, err := field.Required(fields, line, "type")
	if err != nil {
		return err
	}
	kind, _, err := display.Head(name, display.MaxNameBytes)
	if err != nil {
		return err
	}
	switch kind {
	case "thread.started", "turn.started", "turn.completed":
		return nil
	case "item.started", "item.updated", "item.completed":
		value, err := field.Required(fields, line, "item")
		if err != nil {
			return err
		}
		return convertItem(value, "", kind == "item.completed", emit)
	case "error":
		return field.Notice(display.Error, fields, line, "message", emit)
	case "turn.failed":
		return nestedNotice(fields, line, "error", emit)
	default:
		return display.EmitUnknown(kind, emit)
	}
}
