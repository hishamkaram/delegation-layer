package pueue

import (
	"context"
	"os/exec"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	"github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/commandclass"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlwire"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
)

func (c *Client) command(ctx context.Context, consume func() error, args ...string) (CommandResult, error) {
	return c.commandWithSettlement(ctx, consume, nil, args...)
}

func (c *Client) commandWithSettlement(ctx context.Context, consume func() error, settlement *controlCommandSettlement, args ...string) (CommandResult, error) {
	if err := ctx.Err(); err != nil {
		return CommandResult{}, err
	}
	cmd, err := c.prepareCommand(args...)
	if err != nil {
		return CommandResult{}, err
	}
	commandID := ""
	if c.options.Observer != nil || c.options.ControlOwnerExecutable != "" {
		commandID, err = randomid.NewRandomID()
		if err != nil {
			return CommandResult{}, err
		}
	}
	finishWork, err := c.beginCommandWork()
	if err != nil {
		return CommandResult{}, err
	}
	defer func() {
		if finishWork != nil {
			finishWork()
		}
	}()
	statusVersion := ""
	if commandclass.IsJSONStatus(args) {
		statusVersion = c.runtimeBinding.ObservedVersion
	}
	var pending *Pending
	if c.options.ControlOwnerExecutable == "" {
		if consume != nil {
			if consumeErr := consume(); consumeErr != nil {
				return CommandResult{}, consumeErr
			}
		}
		pending = transport.StartOwnedCaptured(cmd, commandID, c.options.Observer, statusVersion, c.options.ReportDiagnostic)
	} else {
		pending = startControlOwnedCapturedWithSettlement(ctx, c.options.ControlOwnerExecutable, cmd, commandID, c.options.Observer, statusVersion, consume, c.options.ReportDiagnostic, settlement)
	}
	finishPending := finishWork
	finishWork = nil
	go func() {
		<-pending.Done()
		finishPending()
	}()
	if statusVersion != "" {
		transport.SetPendingStatusIdentity(pending, c.runtimeBinding, statusVersion)
	}
	result, observeErr := transport.ObserveCommand(ctx, pending, c.options.ObservationTimeout)
	if statusVersion == "" {
		return result, observeErr
	}
	return result, commandstatus.CommandError(ctx, result, observeErr)
}

// prepareCommand constructs the fully bound supervisor command without
// starting a process. It is kept separate so command construction can be
// inspected independently from observer setup, permit consumption, and
// process ownership.
func (c *Client) prepareCommand(args ...string) (*exec.Cmd, error) {
	environment := controlenv.ForCommand(c.options.Environment)
	resolution, err := pathcontext.Resolve(environment, c.options.Resolution, c.options.resolutionPinned)
	if err != nil {
		return nil, err
	}
	commandArgs := make([]string, 0, len(args)+2)
	commandArgs = append(commandArgs, "-c", c.runtimeBinding.ConfigPath)
	commandArgs = append(commandArgs, args...)
	cmd := exec.Command(c.runtimeBinding.ClientExecutable, commandArgs...)
	cmd.Dir = resolution.Cwd
	if cmd.Dir == "" {
		// Saved bindings intentionally omit the caller's working directory. Use
		// the existing config directory for recovery so a removed ambient cwd
		// cannot prevent a bound supervisor command from starting.
		cmd.Dir = filepath.Dir(c.runtimeBinding.ConfigPath)
	}
	cmd.Env = environment
	return cmd, nil
}

func consumePreparedControlCommand(ctx context.Context, request controlwire.Request, consume func() error) error {
	if err := controlwire.ValidateRequest(request); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if consume != nil {
		return consume()
	}
	return nil
}
