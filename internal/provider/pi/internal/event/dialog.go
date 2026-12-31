package event

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/provider/pi/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// ExtensionRequest is Pi's record for everything an extension shows or asks in
// RPC mode.
const ExtensionRequest = "extension_ui_request"

const maxDialogID = 128

// Dialog is a question that an extension asks a person and waits for.
type Dialog struct {
	ID string
	// Timed dialogs resolve themselves; Pi waits forever for the others.
	Timed bool
}

// DecodeDialog reads an extension_ui_request record. The second result is
// false for a request that only shows something and awaits no answer.
func DecodeDialog(value providerjson.Value) (Dialog, bool, error) {
	fields, err := value.Object("id", "method", "timeout")
	if err != nil {
		return Dialog{}, false, err
	}
	method, err := streamfield.RequiredString(fields, "method", maxDialogID)
	if err != nil {
		return Dialog{}, false, err
	}
	switch method {
	case "select", "confirm", "input", "editor":
	default:
		return Dialog{}, false, nil
	}
	id, err := streamfield.RequiredString(fields, "id", maxDialogID)
	if err != nil {
		return Dialog{}, false, err
	}
	timed, err := hasTimeout(fields)
	return Dialog{ID: id, Timed: timed}, true, err
}

// hasTimeout follows Pi, which starts a timer for any number except zero.
func hasTimeout(fields map[string]providerjson.Value) (bool, error) {
	raw, present := fields["timeout"]
	if !present || providerjson.IsBoundedNull(raw) {
		return false, nil
	}
	number, err := raw.Raw(64)
	if err != nil {
		return false, errors.New("dialog timeout is not a number")
	}
	return string(number) != "0", nil
}
