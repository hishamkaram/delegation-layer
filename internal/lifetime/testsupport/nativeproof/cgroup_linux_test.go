//go:build linux

package nativeproof

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/scopepoll"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestCgroupHelperWaitsAfterPIDCollision(t *testing.T) {
	if os.Getenv(linuxCgroupDescendantHelperMode) == "1" {
		RunDescendant(t)
		return
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "setsid.pid")
	if err := os.WriteFile(path+".tmp", []byte("occupied"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Use the cooperative subreaper to detect any surviving sleep process.
	// This exercises the actual descendant helper without requiring a cgroup.
	scope, err := lifetime.CreatePrepared(lifetimeplan.ProcessGroup("fixture", "task", dir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { settleDescendantProbe(t, scope) })
	if err = scope.BindOwnerProcess(); err != nil {
		t.Fatal(err)
	}
	cmd := descendantCommand(t, path, "^TestCgroupHelperWaitsAfterPIDCollision$")
	if err = scope.Configure(cmd); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	cmd.Stdout = &output
	var failure *exec.ExitError
	if err = cmd.Run(); !errors.As(err, &failure) || !bytes.Contains(output.Bytes(), []byte("setsid.pid.tmp")) {
		t.Fatalf("expected PID publication failure: err=%v stdout=%s", err, output.String())
	}
	if data, readErr := os.ReadFile(path + ".tmp"); readErr != nil || string(data) != "occupied" {
		t.Errorf("publication changed unrelated stage: data=%q err=%v", data, readErr)
	}
	if empty, observeErr := scope.Empty(nil); observeErr != nil || !empty {
		t.Errorf("helper returned before waiting for its child: empty=%v err=%v", empty, observeErr)
	}
}

func settleDescendantProbe(t *testing.T, scope *lifetime.Scope) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancel()
	// A regressing helper could leave its finite five-second child adopted.
	// Wait it out and let the same scope reap it even after a failed assertion.
	err := scopepoll.UntilEmpty(ctx, scopepoll.Interval, func() (bool, error) {
		return scope.EmptyContext(ctx, nil)
	}, scopepoll.Sleep)
	if err == nil {
		err = scope.DestroyEmpty()
	}
	if err = errors.Join(err, scope.Release()); err != nil {
		t.Error(err)
	}
}
