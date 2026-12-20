package componentfixture

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestComponentSupervisorPortsStayExplicitAndRootBound(t *testing.T) {
	owner := New(t, Finite)
	base := pueue.Options{}
	configured := owner.SetupOptions(base)
	if base.DaemonStartGuard != nil || base.PrivateGenerationGuard != nil || base.DaemonWaitOwner != nil || configured.DaemonStartGuard != owner || configured.PrivateGenerationGuard != owner || configured.DaemonWaitOwner != owner {
		t.Fatal("component ports became an implicit production grant")
	}
	callbacks := 0
	commit := func() error { callbacks++; return nil }
	if err := owner.GuardPrivateGenerationCommit(t.Context(), owner.root, commit); err != nil {
		t.Fatal(err)
	}
	if err := owner.GuardDaemonStart(t.Context(), owner.root+"-foreign", commit); !errors.Is(err, pueue.ErrInfrastructureOwnerRequired) {
		t.Fatal("component port accepted a foreign root")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := owner.GuardDaemonStart(canceled, owner.root, commit); !errors.Is(err, context.Canceled) {
		t.Fatal("component port ignored caller cancellation")
	}
	owner.mu.Lock()
	owner.closing = true
	owner.mu.Unlock()
	if err := owner.GuardDaemonStart(t.Context(), owner.root, commit); !errors.Is(err, pueue.ErrInfrastructureOwnerRequired) {
		t.Fatal("component port admitted work during cleanup")
	}
	if callbacks != 1 || len(owner.calls) != 1 || owner.calls[0].kind != "commit" {
		t.Fatal("component owner did not record the exact admitted callback")
	}
}

func TestComponentSupervisorCleanupRetainsBorrowersUntilWait(t *testing.T) {
	owner := New(t, Finite)
	store, err := taskdir.InitStore(owner.root)
	owner.OwnStore(t, store)
	if err != nil {
		t.Fatal(err)
	}
	// This synthetic channel tests the completion port, not native placement.
	// Real component setup registers Pueue's sole daemon Wait channel.
	done := make(chan struct{})
	defer close(done)
	if err = owner.RegisterDaemonWait(owner.root, 123, done); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Millisecond)
	defer cancel()
	if err = owner.close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unfinished Wait did not retain fixture: %v", err)
	}
	if _, err = store.PinRootContext(t.Context()); err != nil {
		t.Fatal("unfinished Wait closed borrowed Store")
	}
	if _, err = os.Stat(owner.base); err != nil {
		t.Fatal("unfinished Wait removed fixture paths")
	}
}

func TestComponentSupervisorCleanupRefusesReplacedDirectory(t *testing.T) {
	owner := New(t, Finite)
	held := owner.base + "-held"
	renamed := false
	defer func() {
		if !renamed {
			return
		}
		if err := os.RemoveAll(owner.base); err != nil {
			t.Error(err)
			return
		}
		if err := os.Rename(held, owner.base); err != nil {
			t.Error(err)
		}
	}()
	if err := os.Rename(owner.base, held); err != nil {
		t.Fatal(err)
	}
	renamed = true
	if err := os.Mkdir(owner.base, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(owner.base, "replacement-owned-by-test")
	if err := os.WriteFile(marker, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := owner.close(t.Context()); err == nil {
		t.Fatal("fixture cleanup accepted a replacement directory")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("fixture cleanup removed replacement contents")
	}
}
