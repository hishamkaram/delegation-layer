// Package program runs a program that alerts a person: the person's own
// command, or the system's banner tool.
package program

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/alerts/notice"
	"github.com/hishamkaram/delegation-layer/internal/alerts/setting"
	"github.com/hishamkaram/delegation-layer/internal/callback"
	"github.com/hishamkaram/delegation-layer/internal/task/alertrecord"
)

// Runner bounds and isolates each run.
type Runner struct{ callback.Runner }

// Notify gives the person's command one alert as JSON on standard input.
func (r Runner) Notify(ctx context.Context, command setting.Command, message notice.Notice) (alertrecord.State, error) {
	input, err := message.JSON()
	if err != nil {
		return alertrecord.Unavailable, err
	}
	return r.Alert(ctx, callback.Command{Executable: command.Executable, Timeout: command.Timeout, Input: input})
}

// Alert runs one program and says what its exit proved about the alert.
func (r Runner) Alert(ctx context.Context, command callback.Command) (alertrecord.State, error) {
	result, err := r.Run(ctx, command)
	switch result {
	case callback.Succeeded:
		return alertrecord.Accepted, err
	case callback.Failed:
		return alertrecord.Failed, err
	case callback.TimedOut:
		return alertrecord.TimedOut, err
	case callback.Unavailable:
		return alertrecord.Unavailable, err
	case callback.Uncertain:
	}
	return alertrecord.Uncertain, err
}
