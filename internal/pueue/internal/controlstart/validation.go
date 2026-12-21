package controlstart

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/installedpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func Validate(ctx context.Context, ownerExecutable string, cmd *exec.Cmd) error {
	if ctx == nil || !validExternalControlCommand(ownerExecutable, cmd) {
		return protocol.ErrConfiguration
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if legacyref.IsLegacyStateRunnerPath(filepath.Dir(filepath.Dir(ownerExecutable)), ownerExecutable) {
		return errors.Join(protocol.ErrConfiguration, errors.New("historical runner copy cannot own new control commands"))
	}
	selected, err := installedpath.Canonical(ownerExecutable)
	if err != nil {
		return err
	}
	if legacyref.IsLegacyStateRunnerPath(filepath.Dir(filepath.Dir(selected)), selected) {
		return errors.Join(protocol.ErrConfiguration, errors.New("historical runner copy cannot own new control commands"))
	}
	return nil
}

func validExternalControlCommand(ownerExecutable string, cmd *exec.Cmd) bool {
	if cmd == nil || !validControlOwnerPath(ownerExecutable) {
		return false
	}
	return validControlCommandIdentity(cmd) && validControlCommandState(cmd)
}

func validControlOwnerPath(value string) bool {
	return filepath.IsAbs(value) && filepath.Clean(value) == value
}

func validControlCommandIdentity(cmd *exec.Cmd) bool {
	return validControlOwnerPath(cmd.Path) &&
		len(cmd.Args) > 0 && cmd.Args[0] == cmd.Path &&
		validControlOwnerPath(cmd.Dir)
}

func validControlCommandState(cmd *exec.Cmd) bool {
	// The external owner reconstructs a clean exec.Cmd from immutable fields;
	// process-control fields are neither transported nor inherited.
	return cmd.Stdin == nil && cmd.Stdout == nil && cmd.Stderr == nil &&
		len(cmd.ExtraFiles) == 0 && cmd.SysProcAttr == nil && cmd.Cancel == nil &&
		cmd.Process == nil && cmd.ProcessState == nil && cmd.Err == nil
}
