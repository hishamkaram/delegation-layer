package recheck

import (
	"errors"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

func Validate(a *commandinput.Values, positional []string) error {
	if len(positional) != 1 {
		return errors.New("exactly one task ID is required")
	}
	a.TaskID = positional[0]
	if strings.HasPrefix(a.TaskID, "remote:") {
		return errors.New("recheck is unsupported for remote references")
	}
	return recordid.ValidateTaskID(a.TaskID)
}
