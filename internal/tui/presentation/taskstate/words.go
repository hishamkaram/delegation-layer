// Package taskstate owns the words and the emphasis for what a task is doing.
package taskstate

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func Text(name activity.Name) string {
	if name == activity.WaitingForYou {
		return "waiting for you"
	}
	return string(name)
}

func Reason(reason activity.Reason) string { return strings.ReplaceAll(string(reason), "_", " ") }

func Role(name activity.Name) ui.DisplayRole {
	switch name {
	case activity.WaitingForYou:
		return ui.RoleAttention
	case activity.Working:
		return ui.RolePositive
	case activity.Queued, activity.Starting, activity.Finishing, activity.Ended, activity.Unknown:
		return ui.RoleNeutral
	}
	return ui.RoleNeutral
}
