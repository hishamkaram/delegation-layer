package display

import (
	acpdisplay "github.com/hishamkaram/delegation-layer/internal/provider/acp/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display/field"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// frames is how OpenCode uses ACP.
var frames = acpdisplay.Dialect{Failure: failureNotice, ExitCode: commandExitCode, Item: itemKey}

func commandExitCode(fields map[string]providerjson.Value) (*int, error) {
	return field.ExitCode(fields, "exit", "rawOutput", "metadata")
}

// itemKey starts the key of an item. A child session numbers its own items.
func itemKey(fields map[string]providerjson.Value) (string, error) {
	const name = "opencode/child-session"
	meta, ok := field.Present(fields, "_meta")
	if !ok {
		return "", nil
	}
	tags, err := meta.Object(name)
	if err != nil {
		return "", err
	}
	value, tagged := field.Present(tags, name)
	if !tagged {
		return "", nil
	}
	child, err := value.Object("id")
	if err != nil {
		return "", err
	}
	id, err := field.Identifier(child, value, "id")
	return id + "/", err
}
