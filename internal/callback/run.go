// Package callback runs one program chosen by a person. The run is bounded,
// isolated from the caller's own children and never sees the caller's secrets.
package callback

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	isolatedcmd "github.com/hishamkaram/delegation-layer/internal/execution/isolated"
	cmdreceipt "github.com/hishamkaram/delegation-layer/internal/execution/isolated/receipt"
	installedrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"
)

// Result is what the run proved. Its values are stored in records.
type Result string

const (
	Succeeded Result = "succeeded"
	Failed    Result = "failed"
	TimedOut  Result = "timed_out"
	// Unavailable means the program was never started.
	Unavailable Result = "unavailable"
	// Uncertain means nothing proves whether the program completed.
	Uncertain Result = "uncertain"
)

// Command is one run. The caller has validated its path and timeout.
type Command struct {
	Executable string
	Args       []string
	Timeout    time.Duration
	Input      []byte
}

// Runner owns only this bounded run and its temporary input.
type Runner struct {
	RunnerExecutable string
	Environment      []string
}

// Run reports errors without the paths involved, so a caller may show them.
func (r Runner) Run(ctx context.Context, request Command) (result Result, resultErr error) {
	if info, err := os.Stat(request.Executable); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return Unavailable, nil
	}
	runner, err := installedrunner.ResolveRunner("", r.RunnerExecutable)
	if err != nil {
		return Unavailable, errors.New("installed runner is unavailable")
	}
	input, err := os.CreateTemp("", "delegate-callback-*")
	if err != nil {
		return Unavailable, errors.New("context creation failed")
	}
	defer func() {
		if closeErr := input.Close(); closeErr != nil {
			resultErr = errors.Join(resultErr, errors.New("context close failed"))
		}
		if removeErr := os.Remove(input.Name()); removeErr != nil {
			resultErr = errors.Join(resultErr, errors.New("context removal failed"))
		}
	}()
	if _, err = input.Write(request.Input); err != nil {
		return Unavailable, errors.New("context write failed")
	}
	if _, err = input.Seek(0, 0); err != nil {
		return Unavailable, errors.New("context rewind failed")
	}
	command := exec.Command(request.Executable, request.Args...)
	command.Dir = filepath.Dir(request.Executable)
	command.Env = environment(r.Environment)
	command.Stdin = input
	bounded, cancel := context.WithTimeout(ctx, request.Timeout)
	defer cancel()
	return classify(isolatedcmd.RunNullOutput(bounded, runner, command)), nil
}

func classify(err error) Result {
	if err == nil {
		return Succeeded
	}
	if cmdreceipt.TimedOut(err) {
		return TimedOut
	}
	if _, exited := cmdreceipt.ExitCode(err); exited {
		return Failed
	}
	// Helper or cleanup loss does not prove whether the program completed.
	return Uncertain
}

// environment keeps what a program needs to run and drops everything else,
// including provider credentials.
func environment(inherited []string) []string {
	selected := make([]string, 0)
	for _, entry := range inherited {
		name, _, ok := strings.Cut(entry, "=")
		if ok && (name == "PATH" || name == "HOME" || name == "TMPDIR" || name == "LANG" || strings.HasPrefix(name, "LC_")) {
			selected = append(selected, entry)
		}
	}
	return selected
}
