//go:build linux || darwin

package leasechild

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

type Kill func(context.Context, processidentity.ProcessRef) error

// Each direct command has one Wait owner, installed on every successful Start.
// Cancellation settles that exact child through lifetime's native signal policy.
type Child struct {
	kill    Kill
	command *exec.Cmd
	ref     processidentity.ProcessRef
	done    chan struct{}
	waitErr error
}

func (kill Kill) Start(command *exec.Cmd) (*Child, error) {
	child := &Child{kill: kill, command: command, done: make(chan struct{})}
	if err := command.Start(); err != nil {
		return nil, err
	}
	var observeErr error
	child.ref, observeErr = processwatch.ObserveStartedProcess(command.Process.Pid)
	go func() { child.waitErr = command.Wait(); close(child.done) }()
	return child, observeErr
}

func (c *Child) Wait(ctx context.Context) error {
	select {
	case <-c.done:
		return c.waitErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Child) Close(ctx context.Context) error {
	select {
	case <-c.done:
		return nil
	default:
	}
	if err := incarnation.Validate(c.ref.PID(), c.ref.StartToken()); err != nil {
		return fmt.Errorf("retained unverified direct child %d: %w", c.command.Process.Pid, err)
	}
	signalErr := c.kill(ctx, c.ref)
	if errors.Is(signalErr, syscall.ESRCH) {
		signalErr = nil
	}
	waitErr := c.Wait(ctx)
	var exited *exec.ExitError
	if errors.As(waitErr, &exited) {
		waitErr = nil
	}
	return errors.Join(signalErr, waitErr, processwatch.WaitProcessAbsent(ctx, c.ref))
}

func Finalize(ctx context.Context, child *Child) error {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hanglimit.Duration)
	defer cancel()
	return child.Close(cleanupCtx)
}

func Settle(ctx context.Context, child *Child) error {
	waitErr := child.Wait(ctx)
	return errors.Join(waitErr, Finalize(ctx, child))
}

func (kill Kill) Run(ctx context.Context, command *exec.Cmd) ([]byte, error) {
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	child, startErr := kill.Start(command)
	if child == nil {
		return nil, startErr
	}
	settleErr := Settle(ctx, child)
	// The buffer is read only after the sole Wait has closed the output copier.
	select {
	case <-child.done:
		return output.Bytes(), errors.Join(startErr, settleErr)
	default:
		return nil, errors.Join(startErr, settleErr)
	}
}

func (c *Child) Done() <-chan struct{}                 { return c.done }
func (c *Child) Reference() processidentity.ProcessRef { return c.ref }
func (c *Child) PID() int                              { return c.command.Process.Pid }
