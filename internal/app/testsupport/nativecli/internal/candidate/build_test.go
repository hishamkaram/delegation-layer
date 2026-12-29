package candidate

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/environment"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/subprocess"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestRuntimeRestartCLICompilerRejectsExpiredWorkBudget(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("compiler fixture requires a supported Unix host")
	}
	owner, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	marker := filepath.Join(directory, "compiler-started")
	compiler := filepath.Join(directory, "go")
	pin, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "..", ".go-version"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(directory, ".go-version"), pin, 0o600); err != nil {
		t.Fatal(err)
	}
	program := "#!/bin/sh\nprintf started > \"$DELEGATE_TEST_EXPIRED_COMPILER_MARKER\"\nprintf 'go version go" + strings.TrimSpace(string(pin)) + " " + runtime.GOOS + "/" + runtime.GOARCH + "\\n'\n"
	if err = os.WriteFile(compiler, []byte(program), 0o700); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(owner, "-test.run=^TestRuntimeRestartCLIExpiredCompilerProcess$", hanglimit.ChildTimeout, "--", directory, compiler)
	command.Env = environment.Merge(os.Environ(), map[string]string{"DELEGATE_TEST_EXPIRED_COMPILER_MARKER": marker})
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	runErr := subprocess.Run(ctx, command)
	code, known := subprocess.ExitCode(runErr)
	if !known || code == 0 || !strings.Contains(output.String(), "pinned compiler observation failed") {
		t.Fatalf("expired compiler proof did not reach its intended failure: exit=%d known=%t output=%.2048s", code, known, output.String())
	}
	if _, err = os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("compiler started after the provided work budget expired: %v", err)
	}
}

func TestRuntimeRestartCLIExpiredCompilerProcess(t *testing.T) {
	if os.Getenv("DELEGATE_TEST_EXPIRED_COMPILER_MARKER") == "" {
		return
	}
	if len(os.Args) < 3 {
		t.Fatal("expired compiler proof arguments missing")
	}
	owner, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sourceRoot := os.Args[len(os.Args)-2]
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	requireBuildCompilerWithin(t, ctx, owner, os.Args[len(os.Args)-1], sourceRoot)
	t.Fatal("expired work budget unexpectedly permitted compiler observation")
}
