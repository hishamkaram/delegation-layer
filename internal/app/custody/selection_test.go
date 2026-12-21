package custody_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/guardianrun"
	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"

	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"

	"github.com/hishamkaram/delegation-layer/internal/app/custody"
	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/guardian"
	guardianfixture "github.com/hishamkaram/delegation-layer/internal/guardian/testsupport"
)

func TestLifetimeGuardianWithoutPlacementDoesNotCreateCustody(t *testing.T) {
	for name, newStore := range custodyContractStores() {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			closure, ok := s.records.(guardianclosure.DurableClosureRecords)
			if !ok {
				t.Fatalf("%T is not a closure record family", s.records)
			}
			fixture := guardianfixture.NewRecordFixture(t, s.rootID, s.taskID, s.ownerKind, s.deadline, s.records, s.acquire, nil)
			fixture.Hello(t)
			registration, _ := readCustodyContractRegistration(t, s)
			if registration.CustodyPlacement != nil {
				t.Fatal("new lifetime unexpectedly selected a custody placement")
			}
			fixture.CloseTask(t)
			fixture.ReleaseWorker()
			if err := fixture.WaitRun(t); err != nil {
				t.Fatal(err)
			}
			if err := custody.Release(t.Context(), closure, nil); err != nil {
				t.Fatal(err)
			}
			if pending, err := custody.PendingForRemoval(t.Context(), closure); err != nil || pending {
				t.Fatalf("unplaced lifetime cleanup = %t, %v", pending, err)
			}
			if _, err := os.Lstat(filepath.Join(s.store.Root, ".custody")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("new lifetime created a custody pool: %v", err)
			}
		})
	}
}

// Legacy registrations still release their saved views only after closure,
// including when guardian execution itself returned an error.
func TestLegacyCustodyReleasesOnlyAfterGuardianClosure(t *testing.T) {
	for name, newStore := range custodyContractStores() {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			closure, ok := s.records.(guardianclosure.DurableClosureRecords)
			if !ok {
				t.Fatalf("%T is not a closure record family", s.records)
			}
			placement := custodyfixture.NewPlacement(t)
			seedCustodyContractRegistration(t, s, "test-scope", placement)
			fixture := guardianfixture.NewRecordFixture(t, s.rootID, s.taskID, s.ownerKind, s.deadline, s.records, s.acquire,
				nil)
			fixture.Hello(t)
			registration, _ := readCustodyContractRegistration(t, s)
			custodyfixture.BindView(t, registration)
			if err := custody.Release(t.Context(), closure, nil); err != nil || !custodyfixture.Pending(t, registration) {
				t.Fatalf("release before closure: %v; want view retained", err)
			}
			fixture.CloseTask(t)
			fixture.ReleaseWorker()
			if err := fixture.WaitRun(t); err != nil {
				t.Fatal(err)
			}
			requireGuardianReleaseAfterRunError(t, s, closure, registration)
		})
	}
}

func requireGuardianReleaseAfterRunError(t *testing.T, s custodyContractStore, closure guardianclosure.DurableClosureRecords, registration *lifetimerecord.LifetimeRegistrationRecord) {
	t.Helper()
	var failed *guardian.Guardian
	wantErr := failed.Run(context.Background())
	// Inspection completion with an external supervisor uses neither workspace nor private maintenance callbacks.
	var runtime guardianrun.Runtime
	parsed := runnerargs.Values{TaskID: s.taskID, Inspection: true}
	if err := runtime.Complete(failed, nil, false, s.store, parsed); err == nil || err.Error() != wantErr.Error() || !custodyfixture.Pending(t, registration) {
		t.Fatalf("run without closure records: error %v, want %v and no release", err, wantErr)
	}
	if err := runtime.Complete(failed, closure, false, s.store, parsed); err == nil || err.Error() != wantErr.Error() {
		t.Fatalf("failed run error %v, want unchanged %v", err, wantErr)
	}
	if custodyfixture.Pending(t, registration) {
		t.Fatal("guardian did not release custody after a proven closure")
	}
}
