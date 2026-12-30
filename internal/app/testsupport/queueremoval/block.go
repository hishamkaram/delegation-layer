package queueremoval

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"

	admissionterminal "github.com/hishamkaram/delegation-layer/internal/admission/terminal"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/eventfixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

type Fixture struct {
	root        string
	base        string
	releasePath string
	released    bool
}

func Block(t *testing.T) *Fixture {
	t.Helper()
	store, _, _, job := terminalfixture.NewRecordedTerminalCleanupFixture(t, admissionterminal.TerminalEvidence{})
	if err := pueue.RecordPrivateTerminalEvent(t.Context(), store.Root, job.ID, "0"); err != nil {
		t.Fatal(err)
	}
	if err := pueue.RequestPrivateCandidateQueueMaintenance(t.Context(), store.Root); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(store.Root, ".supervisor")
	if err := os.WriteFile(filepath.Join(base, "block-maintenance-remove"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fixture := &Fixture{
		root:        store.Root,
		base:        base,
		releasePath: filepath.Join(base, "release-maintenance-remove"),
	}
	t.Cleanup(func() { fixture.releaseForCleanup(t) })
	return fixture
}

func (fixture *Fixture) WaitBlocked(t *testing.T) {
	t.Helper()
	runtimefixture.WaitForTestPath(t, filepath.Join(fixture.base, "maintenance-remove-blocked"))
}

func (fixture *Fixture) AssertStillBlocked(t *testing.T) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(fixture.base, "terminal-event-removals")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("maintenance removed row before test release: %v", err)
	}
}

func (fixture *Fixture) Release(t *testing.T) {
	t.Helper()
	if fixture.released {
		return
	}
	if err := os.WriteFile(fixture.releasePath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fixture.released = true
}

func (fixture *Fixture) releaseForCleanup(t *testing.T) {
	t.Helper()
	if fixture.released {
		return
	}
	if err := os.WriteFile(fixture.releasePath, nil, 0o600); err != nil {
		t.Errorf("release maintenance helper: %v", err)
		return
	}
	fixture.released = true
}

func (fixture *Fixture) AssertCompleted(t *testing.T) {
	t.Helper()
	eventfixture.WaitForTestFileContent(t, filepath.Join(fixture.base, "terminal-event-removals"), "7\n")
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if err := pueue.WaitForPrivateQueueMaintenanceIdle(ctx, fixture.root); err != nil {
		t.Fatal(err)
	}
	pending, err := pueue.PrivateQueueMaintenanceRetryNeededContext(ctx, fixture.root)
	if err != nil || pending {
		t.Fatalf("maintenance after owner handoff pending=%t err=%v", pending, err)
	}
}

// Root is the queue whose remove operation is gated by this fixture.
func (f *Fixture) Root() string { return f.root }
