package display

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display/field"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// failureNotice shows the most exact message of an error object: ACP and
// OpenCode 2 put it at the top, OpenCode 1 under data next to a name.
func failureNotice(failure providerjson.Value, emit display.Emit) error {
	fields, err := failure.Object("message", "data", "name")
	if err != nil {
		return err
	}
	if direct, ok := field.Present(fields, "message"); ok {
		return display.EmitNotice(display.Error, direct, emit)
	}
	message, err := field.Nested(fields, "message", "data")
	if err != nil {
		return err
	}
	if message != nil {
		return display.EmitNotice(display.Error, *message, emit)
	}
	name, err := field.Required(fields, failure, "name")
	if err != nil {
		return err
	}
	return display.EmitNotice(display.Error, name, emit)
}
