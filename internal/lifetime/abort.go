package lifetime

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

// OwnedChild retains the sole Wait and the two permitted ways of ending an
// unacknowledged worker. The caller cannot rebind it to another command.
type OwnedChild interface {
	Wait() error
	Abort(context.Context, processidentity.ProcessRef) error
	KillUnwaited() error
}

type ownedChild struct {
	command *exec.Cmd
	process *os.Process
	pid     int
	mu      sync.Mutex
	waiting bool
	childOperations
}

type childOperations struct {
	wait  func() error
	kill  func() error
	abort func(context.Context, processidentity.ProcessRef) error
}

type childBinder func(*os.Process, func() error) childOperations

// StartOwnedChild binds only the process produced by this Start. Even if
// observation then fails, the successful Start has its original Wait owner.
func StartOwnedChild(cmd *exec.Cmd, start, wait func(*exec.Cmd) error) (OwnedChild, error) {
	return startChild(cmd, start, wait, bindChild)
}

func startChild(cmd *exec.Cmd, start, wait func(*exec.Cmd) error, bind childBinder) (OwnedChild, error) {
	if cmd == nil || cmd.Process != nil || cmd.ProcessState != nil || start == nil || wait == nil {
		return nil, scopeerr.ErrUnverifiableLaunch
	}
	if err := start(cmd); err != nil {
		return nil, err
	}
	child := &ownedChild{command: cmd, process: cmd.Process}
	child.wait = func() error { return wait(cmd) }
	if child.process != nil {
		child.pid = child.process.Pid
		child.childOperations = bind(child.process, child.wait)
	}
	return child, nil
}

func (c *ownedChild) bound() bool {
	return c.process != nil && c.pid > 1 && c.command.Process == c.process && c.process.Pid == c.pid
}

func (c *ownedChild) Wait() error {
	c.mu.Lock()
	if c.waiting || c.command.Process != c.process {
		c.mu.Unlock()
		return scopeerr.ErrUnverifiableLaunch
	}
	c.waiting = true
	c.mu.Unlock()
	return c.wait()
}

func (c *ownedChild) Abort(ctx context.Context, ref processidentity.ProcessRef) error {
	if ctx == nil {
		return scopeerr.ErrNilContext
	}
	if err := incarnation.Validate(ref.PID(), ref.StartToken()); err != nil {
		return err
	}
	if !c.bound() || c.pid != ref.PID() {
		return fmt.Errorf("%w: child process handle does not match its identity", scopeerr.ErrUnverifiableLaunch)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.abort(ctx, ref)
}

// KillUnwaited is the only authority when even initial observation failed.
// Do not release the Wait gate until the signal attempt returns.
func (c *ownedChild) KillUnwaited() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.waiting || !c.bound() {
		return scopeerr.ErrUnverifiableLaunch
	}
	return c.kill()
}
