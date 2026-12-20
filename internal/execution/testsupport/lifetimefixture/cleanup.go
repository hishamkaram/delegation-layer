package lifetimefixture

import (
	"context"
	"os/exec"
)

type Cleanup struct {
	Close func(context.Context) error
}

func (Cleanup) StartCommand(_ *exec.Cmd, start func() error) error {
	return start()
}

func (Cleanup) FinishCommand(context.Context, *exec.Cmd) error { return nil }
func (Cleanup) Terminate(context.Context) error                { return nil }
func (owner Cleanup) CloseTask(ctx context.Context) error      { return owner.Close(ctx) }
