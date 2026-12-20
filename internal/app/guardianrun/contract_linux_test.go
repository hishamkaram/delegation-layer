//go:build linux

package guardianrun_test

import (
	"context"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/guardian/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestLifetimeGuardianPersistsIntentBeforeNativeCgroupCreation(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "state"))
	if err != nil {
		t.Fatal(err)
	}
	td, request := lifecyclefixture.NewAppTaskInStore(t, store, testsupport.TaskID, false, nil)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })

	plan, err := lifetime.Prepare(request.RootID, lifetimerecord.LifetimeOwnerTask, request.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Kind() != lifetimebackend.KindCgroupV2 {
		t.Skipf("cgroup v2 delegation unavailable; selected %s", plan.Kind())
	}

	var persistedIntentRead atomic.Bool
	deadline := time.Now().Add(time.Minute).UTC()
	fixture := testsupport.NewRecordFixture(
		t,
		request.RootID,
		request.TaskID,
		lifetimerecord.LifetimeOwnerTask,
		deadline,
		td,
		func(ctx context.Context) (guardiansetup.Owner, error) {
			return td.AcquireLifetimeOwner(ctx)
		},
		func(options *guardiansetup.Options) {
			options.PlanFactory = func(string, string, string) (lifetimeplan.Plan, error) {
				return plan, nil
			}
			options.ScopeFactory = func(lifetimeplan.Plan) (guardiansetup.Scope, error) {
				intent, readErr := td.ReadLifetimeIntent()
				if readErr != nil {
					return nil, fmt.Errorf("read persisted lifetime intent before native creation: %w", readErr)
				}
				persistedPlan, planErr := lifetimeplan.NewPlan(
					lifetimebackend.Kind(intent.ScopeKind),
					lifetimebackend.Assurance(intent.Assurance),
					intent.ScopePlan,
				)
				if planErr != nil {
					return nil, fmt.Errorf("reconstruct persisted lifetime plan: %w", planErr)
				}
				if persistedPlan.Kind() != plan.Kind() ||
					persistedPlan.Assurance() != plan.Assurance() ||
					persistedPlan.Identifier() != plan.Identifier() {
					return nil, fmt.Errorf("persisted lifetime plan changed before native creation")
				}
				persistedIntentRead.Store(true)
				return lifetime.CreatePrepared(persistedPlan)
			}
		},
	)

	fixture.Hello(t)
	fixture.CloseTask(t)
	fixture.ReleaseWorker()
	if runErr := fixture.WaitRun(t); runErr != nil {
		t.Fatalf("guardian with native cgroup: %v", runErr)
	}
	if !persistedIntentRead.Load() {
		t.Fatal("native cgroup was not created from the persisted lifetime intent")
	}
	ready, err := td.StopTerminationReady()
	if err != nil || !ready {
		t.Fatalf("native cgroup stop consumer = ready %t, err %v", ready, err)
	}
}
