package guardianrun_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	admissionlifetimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/lifetimefixture"
	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	guardianrecovery "github.com/hishamkaram/delegation-layer/internal/guardian/recovery"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	guardiantest "github.com/hishamkaram/delegation-layer/internal/guardian/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func newUnlimitedAppTask(t *testing.T) *taskdir.TaskDir {
	t.Helper()
	store, seed, _ := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, seed) })
	request, meta, err := seed.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request.TaskID, meta.TaskID = strings.Repeat("d", 32), strings.Repeat("d", 32)
	request.RequestedConfig.Budget, request.BudgetNanos = "unlimited", 0
	meta.RequestedConfig = request.RequestedConfig
	td, err := store.CreateTask(request.TaskID, request, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := td.Close(); err != nil {
			t.Error(err)
		}
	})
	return td
}

func TestUnlimitedGuardianProductionStoreClosesAndProvesTermination(t *testing.T) {
	td := newUnlimitedAppTask(t)
	request, _, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	fixture := guardiantest.NewRecordFixture(t, request.RootID, request.TaskID, lifetimerecord.LifetimeOwnerTask, time.Time{}, td,
		func(ctx context.Context) (guardiansetup.Owner, error) { return td.AcquireLifetimeOwner(ctx) },
		func(options *guardiansetup.Options) { options.Unlimited = true })
	fixture.Hello(t)
	fixture.RunCommand(t)
	fixture.CloseTask(t)
	fixture.ReleaseWorker()
	if err = fixture.WaitRun(t); err != nil {
		t.Fatal(err)
	}
	registration, err := td.ReadLifetimeRegistration()
	if err != nil {
		t.Fatal(err)
	}
	if !registration.Unlimited || registration.Deadline != "" {
		t.Fatal("guardian invented an execution deadline")
	}
	proof, err := guardianclosure.ReadClosureProof(t.Context(), td)
	if err != nil || !proof.Closed() {
		t.Fatalf("closure=%v err=%v", proof.Closed(), err)
	}
	ready, err := td.StopTerminationReady()
	if err != nil || !ready {
		t.Fatalf("stop consumer ready=%t err=%v", ready, err)
	}
}

func TestUnlimitedRecoveryFailsClosedWithoutCooperativeLaunchProof(t *testing.T) {
	td := newUnlimitedAppTask(t)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	boot := admissionlifetimefixture.CurrentBootID(t)
	_, intentErr := td.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "pg:" + strings.Repeat("a", 32), BootID: boot})
	_, registrationErr := td.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopeID: "pg:" + strings.Repeat("a", 32), BootID: boot})
	if err := errors.Join(intentErr, registrationErr, owner.Release()); err != nil {
		t.Fatal(err)
	}
	if err := guardianrecovery.RecoverTaskLifetime(t.Context(), td); !errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("unproven scope recovery=%v", err)
	}
}
