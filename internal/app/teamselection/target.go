package teamselection

import (
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/teamtarget"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
)

func Resolve(values commandinput.Values, recorded *taskteam.TeamTarget) *taskteam.TeamTarget {
	if recorded != nil {
		target := recorded.Clone()
		return &target
	}
	return teamtarget.Requested(values)
}
