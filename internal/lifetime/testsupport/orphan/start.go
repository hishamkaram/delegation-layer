// Package orphan launches only fixed finite self-descendants in tests where the real parent exits first.
package orphan

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/session"
)

// Provider inherits the two files held by the fixed child across its
// parent's exit. The caller has already staged the finite child config.
func Provider(config string, stdout, stderr *os.File) (int, error) {
	if stdout == nil || stderr == nil {
		return 0, fmt.Errorf("missing child output files: %w", os.ErrInvalid)
	}
	return start([]string{"--child", config}, nil, stdout, stderr)
}

const NestedMode = "DELEGATE_NESTED_FIXTURE_MODE"

// Nested runs the fixed acceptance helper in a private session. The outer
// lifetime owner observes its identity and supplies its bounded release.
func Nested() error {
	_, err := start([]string{"-test.run=^TestNestedSurvivalFixture$"}, []string{
		NestedMode + "=orphan-child",
		"DELEGATE_NESTED_FIXTURE_PARENT_PID=" + strconv.Itoa(os.Getpid()),
	}, nil, nil)
	return err
}

// Only a test whose real parent must exit first can release a process
// handle. The caller still owns proof of the exact descendant's closure.
func start(args, sessionEnv []string, stdout, stderr *os.File) (int, error) {
	executable, err := os.Executable()
	if err != nil {
		return 0, fmt.Errorf("resolving fixture executable: %w", err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return 0, fmt.Errorf("resolving fixture working directory: %w", err)
	}
	// Use the same session settings and last-key-wins environment as Cmd.
	// No Cmd is started, so no Cmd-owned I/O pumps or Wait are abandoned.
	child := exec.Command(executable, args...)
	child.Dir = cwd
	if sessionEnv != nil {
		child.Env = append(os.Environ(), sessionEnv...)
		if err = session.ConfigureIndependentSession(child); err != nil {
			return 0, err
		}
	}
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return 0, err
	}
	if stdout == nil && stderr == nil {
		stdout, stderr = null, null
	}
	process, err := os.StartProcess(executable, child.Args, &os.ProcAttr{
		Dir: cwd, Env: child.Environ(), Files: []*os.File{null, stdout, stderr}, Sys: child.SysProcAttr,
	})
	if err != nil {
		return 0, errors.Join(fmt.Errorf("starting finite fixture child: %w", err), null.Close())
	}
	// Release invalidates Pid on Unix. Publication can fail independently.
	pid := process.Pid
	return pid, errors.Join(process.Release(), null.Close())
}
