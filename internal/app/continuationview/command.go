package continuationview

import (
	"github.com/hishamkaram/delegation-layer/internal/app/shellword"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"

	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func Command(root, taskID, runner string, supervisor *supervisorref.SupervisorRef) string {
	command := "delegate --root " + shellword.Quote(root)
	if supervisor != nil && supervisor.ConfigPath != "" && !supervisorroot.IsPrivateConfig(root, supervisor.ConfigPath) {
		command += " --pueue-config " + shellword.Quote(supervisor.ConfigPath)
	}
	if runner != "" {
		command += " --runner " + shellword.Quote(runner)
	}
	return command + " continue --task " + taskID + " --budget BUDGET --json"
}
