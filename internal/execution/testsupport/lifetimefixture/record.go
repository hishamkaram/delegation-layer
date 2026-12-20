package lifetimefixture

import (
	"context"
	"os/exec"

	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/tracefixture"
)

type Recording struct{ Events *tracefixture.Log }

func (l Recording) StartCommand(_ *exec.Cmd, start func() error) error {
	l.Events.Add("lifetime-start")
	return start()
}

func (l Recording) FinishCommand(context.Context, *exec.Cmd) error {
	l.Events.Add("lifetime-finish")
	return nil
}

func (l Recording) Terminate(context.Context) error {
	l.Events.Add("lifetime-terminate")
	return nil
}

func (l Recording) CloseTask(context.Context) error {
	l.Events.Add("lifetime-close")
	return nil
}
