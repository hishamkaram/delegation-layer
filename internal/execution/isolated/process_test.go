package isolated

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	"github.com/hishamkaram/delegation-layer/internal/execution/isolated/receipt"
	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/raceenv"
)

func TestMain(m *testing.M) {
	if code, handled := RunOwnerMode(os.Args[1:]); handled {
		os.Exit(code)
	}
	raceenv.ShortenChildExits()
	os.Exit(goroutinecheck.Run(m))
}

func TestGoroutineLeakGuard(t *testing.T) { goroutinecheck.VerifyInstalled(t) }

func TestNativeCommandExitHelper(t *testing.T) {
	switch os.Getenv("DELEGATE_NATIVE_COMMAND_TEST") {
	case "success":
		if _, err := os.Stdout.WriteString("preserved output\n"); err != nil {
			t.Fatal(err)
		}
		os.Exit(0)
	case "exit128":
		os.Exit(128)
	case "native-bytes":
		if os.Args[len(os.Args)-2] != "" {
			t.Fatal("empty native argument changed")
		}
		marker, err := os.ReadFile("native-byte-probe")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stdout.Write(append([]byte(os.Args[len(os.Args)-1]), marker...)); err != nil {
			t.Fatal(err)
		}
		os.Exit(0)
	}
}

func TestNativeCommandDedicatedOwnerPreservesNativeArgumentAndDirectoryBytes(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	if runtime.GOOS == "linux" {
		directory = filepath.Join(directory, "project-\xff")
		if mkdirErr := os.Mkdir(directory, 0o700); mkdirErr != nil {
			t.Fatal(mkdirErr)
		}
		replacement := filepath.Join(filepath.Dir(directory), "project-\ufffd")
		if mkdirErr := os.Mkdir(replacement, 0o700); mkdirErr != nil {
			t.Fatal(mkdirErr)
		}
		if writeErr := os.WriteFile(filepath.Join(replacement, "native-byte-probe"), []byte("wrong-directory"), 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	marker := []byte("correct-directory")
	if writeErr := os.WriteFile(filepath.Join(directory, "native-byte-probe"), marker, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	argument := []byte("literal-\xfe")
	want := append(append([]byte{}, argument...), marker...)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	command := exec.Command(executable, "-test.run=^TestNativeCommandExitHelper$", "--", "", string(argument))
	command.Dir = directory
	command.Env = append(os.Environ(), "DELEGATE_NATIVE_COMMAND_TEST=native-bytes")
	var output bytes.Buffer
	command.Stdout = &output
	if runErr := Run(ctx, executable, command); runErr != nil || !bytes.Equal(output.Bytes(), want) {
		t.Fatalf("native command bytes changed: output=%x want=%x error=%v", output.Bytes(), want, runErr)
	}
}

func TestNativeCommandDedicatedOwnerPreservesOutputAndNaturalExit(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"success", "exit128"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
			defer cancel()
			command := exec.Command(executable, "-test.run=^TestNativeCommandExitHelper$")
			command.Dir = t.TempDir()
			command.Env = append(os.Environ(), "DELEGATE_NATIVE_COMMAND_TEST="+mode)
			var output bytes.Buffer
			command.Stdout = &output
			runErr := Run(ctx, executable, command)
			if mode == "success" {
				if runErr != nil || !bytes.Equal(output.Bytes(), []byte("preserved output\n")) {
					t.Fatalf("output/exit lost: %q, %v", output.String(), runErr)
				}
				return
			}
			var exit interface{ ExitCode() int }
			if !errors.As(runErr, &exit) || exit.ExitCode() != 128 {
				t.Fatalf("natural exit not transported: %v", runErr)
			}
		})
	}
}

func TestNativeCommandNullOutputReportsOnlyProvenCallbackExit(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode string
		code int
	}{{"success", 0}, {"exit128", 128}} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
			defer cancel()
			stdin, err := os.CreateTemp(t.TempDir(), "context-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := stdin.Close(); err != nil {
					t.Error(err)
				}
			})
			command := exec.Command(executable, "-test.run=^TestNativeCommandExitHelper$")
			command.Dir = t.TempDir()
			command.Env = []string{"DELEGATE_NATIVE_COMMAND_TEST=" + tc.mode}
			command.Stdin = stdin
			var output bytes.Buffer
			command.Stdout = &output
			command.Stderr = &output
			runErr := RunNullOutput(ctx, executable, command)
			code, proven := receipt.ExitCode(runErr)
			if !proven || code != tc.code || output.Len() != 0 {
				t.Fatalf("exit=%d proven=%t output=%q err=%v", code, proven, output.String(), runErr)
			}
			if _, proven = receipt.ExitCode(errors.Join(runErr, errors.New("helper closure unproven"))); proven {
				t.Fatal("cleanup fault became proven callback exit")
			}
		})
	}
}

func TestNativeCommandDedicatedOwnerSupportsUnlimitedExecution(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable, "-test.run=^TestNativeCommandExitHelper$")
	command.Dir = t.TempDir()
	command.Env = append(os.Environ(), "DELEGATE_NATIVE_COMMAND_TEST=success")
	var output bytes.Buffer
	command.Stdout = &output
	workErr, stopErr := execution.RunSupervised(time.Time{}, execution.SupervisedOptions{Unlimited: true, Stopper: unexpectedBudgetStop{}}, func(scope execution.PreflightScope) error {
		return Run(scope.Context(), executable, command)
	})
	if workErr != nil || stopErr != nil {
		t.Fatalf("unlimited command failed: work=%v stop=%v", workErr, stopErr)
	}
	if output.String() != "preserved output\n" {
		t.Fatalf("unlimited native command lost captured output: %q", output.String())
	}
}

type unexpectedBudgetStop struct{}

func (unexpectedBudgetStop) PrepareBudget(time.Time) (expiry.BudgetRequest, error) {
	return nil, errors.New("unlimited native command requested a budget stop")
}
