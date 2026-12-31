package display

import (
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display/field"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// message shows what the agent wrote. Messages of the user, of tools and of
// extensions are not the agent's.
func message(line providerjson.Value, emit display.Emit) error {
	fields, err := line.Object("message")
	if err != nil {
		return err
	}
	value, err := field.Required(fields, line, "message")
	if err != nil {
		return err
	}
	fields, err = value.Object("role", "content", "errorMessage")
	if err != nil {
		return err
	}
	role, _, err := field.Text(fields, "role", display.MaxNameBytes)
	if err != nil || role != "assistant" {
		return err
	}
	content, err := field.Required(fields, value, "content")
	if err != nil {
		return err
	}
	if err = written(content, line.Start, emit); err != nil {
		return err
	}
	if _, failed := field.Present(fields, "errorMessage"); !failed {
		return nil
	}
	return field.Notice(display.Error, fields, value, "errorMessage", emit)
}

// written shows each text block as an item of its own. Pi gives a message no
// ID, so the key is the place of its line in the output.
func written(content providerjson.Value, line int64, emit display.Emit) error {
	block := 0
	return content.Array(func(value providerjson.Value) error {
		block++
		fields, err := value.Object("type", "text")
		if err != nil {
			return err
		}
		kind, _, err := field.Text(fields, "type", display.MaxNameBytes)
		if err != nil || kind != "text" {
			return err
		}
		text, err := field.Required(fields, value, "text")
		if err != nil {
			return err
		}
		return display.EmitText(text, "message-"+strconv.FormatInt(line, 10)+"-"+strconv.Itoa(block), display.Replace, emit)
	})
}
