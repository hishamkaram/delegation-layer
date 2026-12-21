package hookaction

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/hookconfig"
)

func TestExecutionHooksUseFiniteRealOperations(t *testing.T) {
	cmd := exec.Command("/bin/echo", "literal;token")
	startErr := startFailed(cmd)
	if startErr == nil {
		t.Fatal("start-failed hook unexpectedly started a process")
	}

	var captured bytes.Buffer
	captureErr := captureFailed("stdout", &captured, strings.NewReader(strings.Repeat("x", hookCapturePrefix+10)))
	if !errors.Is(captureErr, errCaptureHook) || captured.Len() != hookCapturePrefix {
		t.Fatalf("capture hook err=%v bytes=%d", captureErr, captured.Len())
	}

	start := time.Now()
	if err := Wait(hookconfig.HookConfig{Mode: hookconfig.HookStartDelayed, DelayMS: 15}); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < 10*time.Millisecond || elapsed > time.Second {
		t.Fatalf("start delay=%s", elapsed)
	}
	release := filepath.Join(t.TempDir(), "release")
	if err := os.WriteFile(release, []byte("release\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	if err := Wait(hookconfig.HookConfig{Mode: hookconfig.HookStartDelayed, DelayMS: 10_000, ReleasePath: release}); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("existing release did not unblock delayed start")
	}

	cmd = exec.Command("/usr/bin/true")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := waitFailed(cmd); !errors.Is(err, errWaitHook) {
		t.Fatal(err)
	}
}
