// Package retirementtest retires fixture tasks through the production task
// store so consumer tests exercise real retirement records and absences.
package retirementtest

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retirementfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

// CloseLifetime records a complete, natively closed lifetime that ended for
// cause without a seal, so the task is eligible as unpublished history.
func CloseLifetime(t testing.TB, td *taskdir.TaskDir, cause string) {
	t.Helper()
	ctx := context.Background()
	owner, err := ownerlease.Acquire(ctx, t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	deadline := time.Now().UTC().Add(time.Hour)
	if _, err = td.RecordLifetimeIntentContext(ctx, lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "retirement-plan", BootID: "retirement-boot", Deadline: deadline}); err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeRegistrationContext(ctx, lifetimefacts.LifetimeRegistrationFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopeID: "retirement-scope", BootID: "retirement-boot", Deadline: deadline}); err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeWorkerContext(ctx, lifetimefacts.LifetimeWorkerFacts{PID: 1234, ProcessStart: "retirement-start", BootID: "retirement-boot"}); err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeTerminationContext(ctx, cause); err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeWorkerAbsenceContext(ctx, lifetimerecord.LifetimeAbsenceExactWorker, "retirement-boot"); err != nil {
		t.Fatal(err)
	}
}

// Retire closes td's lifetime, closes its handle, activates retention and
// retires the task. The caller keeps ownership of store.
func Retire(t testing.TB, store *taskdir.Store, td *taskdir.TaskDir) {
	t.Helper()
	CloseLifetime(t, td, lifetimerecord.LifetimeTerminationBudget)
	if err := td.Close(); err != nil {
		t.Fatal(err)
	}
	EnableRetention(t, store)
	RetireClosed(t, store, td.TaskID)
}

// EnableRetention activates retention for store's root. Activation needs the
// store exclusively, so a test racing a writer enables it first.
func EnableRetention(t testing.TB, store *taskdir.Store) {
	t.Helper()
	if err := store.EnableTaskRetentionContext(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// RetireClosed retires id in a retention-enabled store; the caller already
// closed its lifetime. Open handles stay the caller's, and a writer racing
// this call observes the retirement.
func RetireClosed(t testing.TB, store *taskdir.Store, id string) {
	t.Helper()
	result, err := store.RetireTaskContext(context.Background(), id, time.Now().Add(time.Hour), retirementfixture.Guard{})
	if err != nil || !result.Retired {
		t.Fatalf("fixture retirement = %+v, %v", result, err)
	}
}

// CorruptRecord replaces id's retirement record with unparsable bytes, as a
// damaged tombstone. The path mirrors the store layout .retention/ids/<id>.json;
// a layout change makes consumer tests fail loudly rather than pass vacuously,
// because the absent task would then classify as never created.
func CorruptRecord(t testing.TB, store *taskdir.Store, id string) {
	t.Helper()
	path := filepath.Join(store.Root, ".retention", "ids", id+".json")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("retirement record of %s: %v", id, err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
}
