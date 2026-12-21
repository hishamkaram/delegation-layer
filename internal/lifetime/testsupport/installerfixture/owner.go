//go:build darwin || linux

// Package installerfixture owns exactly one install.sh interruption and Wait.
package installerfixture

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	lifetimesession "github.com/hishamkaram/delegation-layer/internal/lifetime/session"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/installerfixture/internal/rendezvous"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/installerfixture/internal/scenario"
)

// A shell cannot trap signals ignored on entry (for example under nohup).
const enterInstaller = `import os, signal, sys
for number in (signal.SIGHUP, signal.SIGINT, signal.SIGTERM):
    signal.signal(number, signal.SIG_DFL)
os.execvp("sh", ["sh", sys.argv[1]])
`

type sender func(context.Context, processidentity.ProcessRef, syscall.Signal) error

// Run accepts a fixed case, never a target or an arbitrary command line.
// The harness supplies the checkout as cwd and the private case as HOME.
func Run(name string, send sender) (int, error) {
	steps, err := scenario.Steps(name)
	if err != nil {
		return 0, err
	}
	python, home := os.Getenv("TEST_PYTHON"), os.Getenv("HOME")
	if !testing.Testing() || !filepath.IsAbs(python) || !filepath.IsAbs(home) {
		return 0, errors.New("installer fixture requires the test interpreter and private case")
	}
	script, err := filepath.Abs("install.sh")
	if err != nil {
		return 0, err
	}
	cmd := exec.Command(python, "-I", "-c", enterInstaller, script)
	cmd.Dir = home
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), "TEST_INTERRUPT_COMMAND="+steps[0].Phase,
		fmt.Sprintf("TEST_REPEAT_SIGNAL=%t", len(steps) == 2))
	if err := lifetimesession.ConfigureIndependentSession(cmd); err != nil {
		return 0, err
	}
	return runInstaller(cmd, steps, send)
}

func runInstaller(cmd *exec.Cmd, steps []scenario.Step, send sender) (int, error) {
	input, gate, err := os.Pipe()
	if err != nil {
		return 0, err
	}
	proof, output, err := os.Pipe()
	if err != nil {
		return 0, errors.Join(err, input.Close(), gate.Close())
	}
	// Only the child side is inherited. The shims have no signal authority.
	cmd.ExtraFiles = []*os.File{input, output}
	if err = cmd.Start(); err != nil {
		return 0, errors.Join(err, input.Close(), output.Close(), gate.Close(), proof.Close())
	}
	err = errors.Join(input.Close(), output.Close())
	if err == nil {
		err = interrupt(cmd.Process, steps, gate, proof, send)
	}
	// Closing the gate releases even a shim waiting on an aborted exchange.
	// Delay the sole Wait until after the last signal. The direct child's PID
	// cannot be recycled while we verify its live native identity.
	err = errors.Join(err, gate.Close())
	if err == nil {
		err = rendezvous.Finished(proof)
	}
	err = errors.Join(err, proof.Close())
	waitErr := cmd.Wait()
	var exited *exec.ExitError
	if waitErr != nil && !errors.As(waitErr, &exited) {
		return 0, errors.Join(err, waitErr)
	}
	if !cmd.ProcessState.Exited() {
		return 0, errors.Join(err, errors.New("installer did not exit through its trap"), waitErr)
	}
	return cmd.ProcessState.ExitCode(), err
}

func interrupt(child *os.Process, steps []scenario.Step, gate, proof *os.File, send sender) error {
	identity, err := processwatch.ObserveStartedProcess(child.Pid)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(7 * time.Second)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	if err := proof.SetReadDeadline(deadline); err != nil {
		return err
	}
	for _, step := range steps {
		if err := rendezvous.Confirm(proof, gate, step.Phase); err != nil {
			return err
		}
		if err := requirePresent(identity); err != nil {
			return err
		}
		if err := send(ctx, identity, step.Signal); err != nil {
			return fmt.Errorf("signal installer at %s: %w", step.Phase, err)
		}
		if err := requirePresent(identity); err != nil {
			return err
		}
		if err := rendezvous.Release(gate); err != nil {
			return err
		}
	}
	return nil
}

func requirePresent(identity processidentity.ProcessRef) error {
	present, err := processwatch.ProcessPresent(identity)
	if err != nil {
		return err
	}
	if !present {
		return errors.New("installer disappeared during interruption")
	}
	return nil
}
