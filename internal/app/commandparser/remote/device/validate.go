package device

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
)

func Validate(a commandinput.Values, positional []string) (commandinput.Values, error) {
	if len(positional) != 0 {
		return a, errors.New("unexpected device arguments")
	}
	switch a.RemoteAction {
	case "list":
	case "probe", "trust":
		if a.Device == "" {
			return a, errors.New("device required")
		}
	default:
		return a, fmt.Errorf("unknown devices action %q", a.RemoteAction)
	}
	return a, nil
}
