//go:build linux || darwin

package lifetime

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeenv"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func cleanupProcessGroupTestScope(t *testing.T, scope *Scope) {
	t.Helper()
	if destroyErr := scope.DestroyEmpty(); destroyErr != nil {
		t.Errorf("scope DestroyEmpty: %v", destroyErr)
	}
	if releaseErr := scope.Release(); releaseErr != nil {
		t.Errorf("scope Release: %v", releaseErr)
	}
}

func TestProcessGroupConfigureRejectsConflictingSysProcAttr(t *testing.T) {
	scope, _ := commandForProcessGroup(t, "sleep 1")
	t.Cleanup(func() { cleanupProcessGroupTestScope(t, scope) })

	cmd := exec.Command("sleep", "1")
	attr := &syscall.SysProcAttr{Setpgid: true, Pgid: 1234}
	cmd.SysProcAttr = attr
	if err := scope.Configure(cmd); !errors.Is(err, scopeerr.ErrConflictingSysProc) {
		t.Fatalf("Configure error = %v, want ErrConflictingSysProc", err)
	}
	if cmd.SysProcAttr != attr || attr.Pgid != 1234 {
		t.Fatalf("Configure changed conflicting SysProcAttr: %#v", cmd.SysProcAttr)
	}
}

func TestProcessGroupConfigureReplacesReservedScopeMarker(t *testing.T) {
	ref, err := NewRef(lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, "pg:"+strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	scope, err := Open(ref)
	if errors.Is(err, scopeerr.ErrUnsupported) {
		t.Skip("process-group scopes are unsupported on this platform")
	}
	if err != nil {
		t.Fatal(err)
	}
	if err = scope.BindOwnerProcess(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupProcessGroupTestScope(t, scope) })

	prefix := scopeenv.Key + "="
	cmd := exec.Command("sleep", "1")
	cmd.Env = []string{"EXAMPLE=value", prefix + "stale", prefix + "older"}
	if err = scope.Configure(cmd); err != nil {
		t.Fatal(err)
	}
	markerCount := 0
	for _, entry := range cmd.Env {
		if strings.HasPrefix(entry, prefix) {
			markerCount++
			if entry != prefix+ref.Identifier() {
				t.Fatalf("scope marker = %q, want %q", entry, prefix+ref.Identifier())
			}
		}
	}
	if markerCount != 1 {
		t.Fatalf("scope marker count = %d, want 1", markerCount)
	}
}

func TestProcessGroupRejectsStaleLaunchIdentityBeforeSignal(t *testing.T) {
	scope, cmd := commandForProcessGroup(
		t, `trap ':' TERM; i=0; while [ "$i" -lt 5 ]; do sleep 1; i=$((i + 1)); done`,
	)
	t.Cleanup(func() { cleanupProcessGroupTestScope(t, scope) })
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	launchRef, err := scope.ObserveStarted(cmd.Process.Pid)
	if err != nil {
		waitErr := cmd.Wait()
		t.Logf("failed launch exited with: %v", waitErr)
		t.Fatal(err)
	}
	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()
	staleRef, err := launchidentity.NewLaunchRef(launchRef.PID(), launchRef.StartToken()+":stale", launchRef.PGID())
	if err != nil {
		t.Fatal(err)
	}
	staleCtx, cancelStale := context.WithTimeout(context.Background(), hanglimit.Duration)
	if termErr := scope.Terminate(staleCtx, []launchidentity.LaunchRef{staleRef}); !errors.Is(termErr, scopeerr.ErrUnverifiableLaunch) {
		cancelStale()
		t.Fatalf("stale Terminate error = %v, want ErrUnverifiableLaunch", termErr)
	}
	cancelStale()
	exists, err := processGroupExists(launchRef.PGID())
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatal("stale identity termination removed the process group")
	}
	validCtx, cancelValid := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancelValid()
	if termErr := scope.Terminate(validCtx, []launchidentity.LaunchRef{launchRef}); termErr != nil {
		t.Fatalf("valid Terminate error = %v", termErr)
	}
	if waitErr := <-waitDone; waitErr == nil {
		t.Fatal("terminated command returned nil Wait error")
	}
}

func TestProcessGroupTerminateIsIdempotentAfterEmpty(t *testing.T) {
	scope, cmd := commandForProcessGroup(t, "sleep 0.05")
	t.Cleanup(func() { cleanupProcessGroupTestScope(t, scope) })
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	launchRef, err := scope.ObserveStarted(cmd.Process.Pid)
	if err != nil {
		if waitErr := cmd.Wait(); waitErr != nil {
			t.Logf("failed launch exited with: %v", waitErr)
		}
		t.Fatal(err)
	}
	if waitErr := cmd.Wait(); waitErr != nil {
		t.Fatal(waitErr)
	}
	firstCtx, cancelFirst := context.WithTimeout(context.Background(), hanglimit.Duration)
	if termErr := scope.Terminate(firstCtx, []launchidentity.LaunchRef{launchRef}); termErr != nil {
		cancelFirst()
		t.Fatalf("first empty Terminate error = %v", termErr)
	}
	cancelFirst()
	secondCtx, cancelSecond := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancelSecond()
	if termErr := scope.Terminate(secondCtx, []launchidentity.LaunchRef{launchRef}); termErr != nil {
		t.Fatalf("second empty Terminate error = %v", termErr)
	}
	empty, err := scope.Empty([]launchidentity.LaunchRef{launchRef})
	if err != nil {
		t.Fatal(err)
	}
	if !empty {
		t.Fatal("Empty reported a terminated process group as populated")
	}
}

func TestProcessGroupEmptyRejectsMalformedLaunchRef(t *testing.T) {
	scope, _ := commandForProcessGroup(t, "sleep 1")
	t.Cleanup(func() { cleanupProcessGroupTestScope(t, scope) })
	badRef, err := launchidentity.NewLaunchRef(12345, "linux:1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scope.Empty([]launchidentity.LaunchRef{badRef}); err == nil {
		t.Fatal("Empty accepted an unverifiable launch reference")
	}
}

func TestProcessGroupDestroyEmptyIsNonDestructive(t *testing.T) {
	launchRef, err := launchidentity.NewLaunchRef(12345, "test:1", 12345)
	if err != nil {
		t.Fatal(err)
	}
	scope := &processGroupScope{
		identifier: "pg:" + strings.Repeat("c", 32),
	}

	scope.ownership.Register(launchRef)
	if err := scope.destroyEmpty(); err != nil {
		t.Fatalf("destroyEmpty: %v", err)
	}
	if registered := scope.ownership.Roots(nil); len(registered) != 1 || registered[0] != launchRef {
		t.Fatalf("destroyEmpty changed process-group state: %#v", scope.ownership)
	}
}

func TestProcessGroupOwnerlessObservationNeverAuthorizesEmpty(t *testing.T) {
	scope := &processGroupScope{identifier: "pg:" + strings.Repeat("d", 32)}
	empty, err := scope.emptyContext(t.Context(), nil)
	if empty || !errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("ownerless Empty = (%t, %v), want false/ErrUnverifiableLaunch", empty, err)
	}
	if err = scope.terminate(t.Context(), nil); !errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("ownerless Terminate = %v, want ErrUnverifiableLaunch", err)
	}
}
