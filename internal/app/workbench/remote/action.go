package remote

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	remoteargs "github.com/hishamkaram/delegation-layer/internal/app/commandparser/remote"
)

func Validate(a commandinput.Values) (commandinput.Values, error) {
	switch a.RemoteAction {
	case "list", "reconcile", "usage", "retire":
	default:
		return a, errors.New("remote action is not an interactive operation")
	}
	var positional []string
	if a.RemoteAction != "list" {
		positional = []string{a.TaskID}
	}
	return remoteargs.Validate(a, positional, false)
}
