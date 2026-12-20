package teaminput

import (
	"errors"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
)

func Resolve(a *commandinput.Values, definition, fallback io.Reader) (io.Reader, error) {
	if definition != nil {
		if a.TeamDefinition != "" && a.TeamDefinition != "-" {
			return nil, errors.New("team definition requires exactly one file or reader source")
		}
		a.TeamDefinition, fallback = "-", definition
	} else if a.TeamDefinition == "-" && (a.TeamAction == "register" || a.TeamAction == "update") {
		return nil, errors.New("team definition requires a per-operation reader")
	}
	return fallback, nil
}
