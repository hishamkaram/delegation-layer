// Package field reads the fields of a provider's output that people are shown.
package field

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
)

// Present returns a field that the provider sent with a value; null means none.
func Present(fields map[string]providerjson.Value, name string) (providerjson.Value, bool) {
	value, ok := fields[name]
	return value, ok && !providerjson.IsBoundedNull(value)
}

// Required returns a field of parent or says where it is missing.
func Required(fields map[string]providerjson.Value, parent providerjson.Value, name string) (providerjson.Value, error) {
	value, ok := Present(fields, name)
	if !ok {
		return value, &fieldfault.FieldError{Code: "missing_field", Offset: parent.Start, Field: name}
	}
	return value, nil
}

// Text returns the start of a string field, or nothing when there is none.
func Text(fields map[string]providerjson.Value, name string, limit int) (string, bool, error) {
	value, ok := Present(fields, name)
	if !ok {
		return "", false, nil
	}
	return display.Head(value, limit)
}

// Notice shows a string field of parent as what the provider says itself.
func Notice(level display.Level, fields map[string]providerjson.Value, parent providerjson.Value, name string, emit display.Emit) error {
	message, err := Required(fields, parent, name)
	if err != nil {
		return err
	}
	return display.EmitNotice(level, message, emit)
}

// AddContent joins the texts of a tool result, which is a list of blocks where
// only the text blocks have a text.
func AddContent(output *display.Tail, content providerjson.Value) error {
	return content.Array(func(block providerjson.Value) error { return AddText(output, block, "text") })
}

// AddText adds a string field of object to output, if it has one.
func AddText(output *display.Tail, object providerjson.Value, name string) error {
	fields, err := object.Object(name)
	if err != nil {
		return err
	}
	if written, ok := Present(fields, name); ok {
		return output.Add(written)
	}
	return nil
}
