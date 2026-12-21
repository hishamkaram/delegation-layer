package subprocess

import (
	"context"
	"errors"
	"os/exec"

	"github.com/hishamkaram/delegation-layer/internal/execution/scopedcmd"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Actual CLI processes retain their outside context. The shared pipe/Wait
// owner joins each finite public command; it adds no native task containment.
type runtimeRestartCLICommandScope struct{ ctx context.Context }

func (s runtimeRestartCLICommandScope) Context() context.Context { return s.ctx }
func (s runtimeRestartCLICommandScope) StartCommand(_ *exec.Cmd, start func() error) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	return start()
}
func (runtimeRestartCLICommandScope) FinishCommand(*exec.Cmd) error { return nil }

func Run(ctx context.Context, command *exec.Cmd) error {
	return scopedcmd.Run(runtimeRestartCLICommandScope{ctx: ctx}, command, scopedcmd.Hooks{})
}

func ExitCode(err error) (int, bool) {
	if err == nil {
		return 0, true
	}
	code := -1
	valid := prooferr.AllErrorCauses(err, func(cause error) bool {
		var exit *exec.ExitError
		if !errors.As(cause, &exit) || !exit.Exited() || code >= 0 && exit.ExitCode() != code {
			return false
		}
		code = exit.ExitCode()
		return true
	})
	return code, valid && code >= 0
}
