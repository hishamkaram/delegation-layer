package route

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

func ValidateTaskID(id string) error {
	return recordid.ValidateTaskID(strings.TrimPrefix(id, "remote:"))
}

func IsRemoteCommand(a commandinput.Values) bool {
	return a.Command == "devices" || a.Command == "remote" || a.Device != "" || strings.HasPrefix(a.TaskID, "remote:")
}
