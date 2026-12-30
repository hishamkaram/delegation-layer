package connectorrequest_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"

	"golang.org/x/sys/unix"
)

func TestConnectorJSONInputProcess(t *testing.T) {
	encoded := os.Getenv("DELEGATE_CONNECTOR_INPUT_FIXTURE")
	if encoded == "" {
		return
	}
	var args []string
	if err := json.Unmarshal([]byte(encoded), &args); err != nil {
		t.Fatal(err)
	}
	var output, diagnostics bytes.Buffer
	started := time.Now()
	code := app.Run(args, &output, &diagnostics, app.Dependencies{Input: os.Stdin, Environment: []string{}})
	if code == 0 || time.Since(started) > 2*time.Second {
		t.Fatalf("invalid/stalled input did not fail within its bound: code%d output%s diagnostics%s", code, output.String(), diagnostics.String())
	}
	if args[0] == "dispatch" && (code != 2 || !strings.Contains(diagnostics.String(), `unknown flag "--expected-spec-sha256"`)) {
		t.Fatalf("dispatch accepted unsupported spec flag: code%d diagnostics%s", code, diagnostics.String())
	}
	if _, err := os.Stdin.Stat(); err != nil {
		t.Fatalf("command closed borrowed stdin: %v", err)
	}
}

func TestConnectorJSONInputAndInvalidDispatchFailBeforePreparation(t *testing.T) {
	for _, name := range []string{"fifo", "stalled-stdin", "dispatch-spec-alone", "dispatch-spec-guarded"} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			root := filepath.Join(base, "must-remain-absent")
			runConnectorJSONInputChild(t, connectorJSONProcessArguments(t, name, base, root))
			if _, statErr := os.Stat(root); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("invalid input prepared root: %v", statErr)
			}
		})
	}
}

func connectorJSONProcessArguments(t *testing.T, name, base, root string) []string {
	t.Helper()
	if strings.HasPrefix(name, "dispatch-spec") {
		args := []string{"dispatch", "--root", root, "--expected-spec-sha256", strings.Repeat("a", 64), "--json"}
		if name == "dispatch-spec-guarded" {
			args = append(args, "--expected-root", "fixture-root", "--expected-project", "fixture-project", "--origin", "-")
		}
		return args
	}
	origin := "-"
	if name == "fifo" {
		origin = filepath.Join(base, "origin.fifo")
		if err := unix.Mkfifo(origin, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return []string{"resolve", strings.Repeat("a", 32), "--root", root, "--expected-root", "fixture-root", "--expected-project", "fixture-project", "--expected-origin", origin, "--control-timeout", "100ms", "--json"}
}

func runConnectorJSONInputChild(t *testing.T, args []string) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := writer.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	child := exec.Command(executable, "-test.run=^TestConnectorJSONInputProcess$", "-test.count=1", hanglimit.ChildTimeout)
	child.Env = append(os.Environ(), "DELEGATE_CONNECTOR_INPUT_FIXTURE="+string(encoded))
	child.Stdin = reader
	output, runErr := child.CombinedOutput()
	if child.ProcessState == nil || !child.ProcessState.Exited() || runErr != nil {
		t.Fatalf("bounded input child was not successfully joined: %v: %s", runErr, output)
	}
}

func TestConnectorRejectsIgnoredContextGuardFlags(t *testing.T) {
	for _, flag := range []string{"--expected-root", "--expected-project", "--expected-origin"} {
		_, err := commandparser.ParseArguments([]string{"context", "inspect", flag, "ignored"})
		if err == nil || !strings.Contains(err.Error(), "context does not accept task") {
			t.Fatalf("context accepted ignored %s: %v", flag, err)
		}
	}
	for _, flag := range []string{"--expected-project", "--expected-origin"} {
		_, err := commandparser.ParseArguments([]string{"origin", "inventory", "--gateway-id", "gateway", "--generation", "generation", "--expected-root", strings.Repeat("a", 64), flag, "ignored"})
		if err == nil || !strings.Contains(err.Error(), "origin does not accept task") {
			t.Fatalf("origin accepted ignored %s: %v", flag, err)
		}
	}
}

func TestConnectorDoesNotBroadenSchedulerRunContext(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := app.RunContext(t.Context(), []string{"status", strings.Repeat("a", 32), "--root", t.TempDir(), "--json"}, &stdout, &stderr, app.Dependencies{})
	if code != 2 || !strings.Contains(stderr.String(), "context execution requires a scheduler command") || stdout.Len() != 0 {
		t.Fatalf("scheduler context executed finite command: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}
