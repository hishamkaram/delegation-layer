//go:build linux || darwin

package session

import (
	"fmt"
	"os/exec"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

// ConfigureIndependentSession isolates an infrastructure process from the
// caller's terminal, process group, and session. The caller retains ownership
// of starting and waiting for the command.
func ConfigureIndependentSession(cmd *exec.Cmd) error {
	if cmd == nil {
		return fmt.Errorf("%w: nil command", scopeerr.ErrInvalidRef)
	}
	if cmd.Process != nil || cmd.ProcessState != nil {
		return fmt.Errorf("%w: command has already started", scopeerr.ErrConflictingSysProc)
	}
	attr := syscall.SysProcAttr{}
	if cmd.SysProcAttr != nil {
		attr = *cmd.SysProcAttr
		if attr.Setctty || attr.Foreground || attr.Ctty != 0 || attr.Pgid != 0 || attr.Setpgid {
			return fmt.Errorf("%w: independent session conflicts with terminal or PGID settings", scopeerr.ErrConflictingSysProc)
		}
		if attr.Setsid {
			return nil
		}
	}
	attr.Setsid = true
	cmd.SysProcAttr = &attr
	return nil
}
