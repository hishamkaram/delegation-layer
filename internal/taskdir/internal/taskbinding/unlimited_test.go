package taskbinding_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

func preparedUnlimitedTask(t *testing.T) *taskdir.TaskDir {
	t.Helper()
	store := storefixture.Open(t, taskdir.InitStore)
	request, meta, brief := taskfixture.Input(t, store.RootID)
	request.RequestedConfig.Budget, request.BudgetNanos = "unlimited", 0
	meta.RequestedConfig = request.RequestedConfig
	meta.SupervisorConfig.ClientExecutable = "/fake/pueue"
	meta.SupervisorConfig.ClientSHA256 = taskdigest.ComputeSHA256([]byte("client"))
	meta.SupervisorConfig.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("resolved"))
	directory, err := store.CreateTask(request.TaskID, request, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, directory.Close()) })
	return directory
}

func TestUnlimitedTaskStartAndUserStopRetainBudgetBinding(t *testing.T) {
	directory := preparedUnlimitedTask(t)
	start, err := directory.PrepareStart(0)
	testassert.Must(t, err)
	record, err := start.Record()
	testassert.Must(t, err)
	if !record.BudgetUnlimited || record.BudgetNanos != 0 {
		t.Fatal("start permit dropped the unlimited budget binding")
	}
	testassert.Must(t, start.Release())
	_, _, err = directory.PreparedRecords()
	testassert.Must(t, err)
	stop, err := directory.PrepareStop("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "user", time.Time{})
	testassert.Must(t, err)
	testassert.Must(t, stop.Release())
	request, err := directory.ReadStopRequest("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	testassert.Must(t, err)
	if !request.BudgetUnlimited || request.BudgetNanos != 0 || request.Deadline != "" {
		t.Fatal("user cancellation lost the unlimited budget binding")
	}
}

func TestUnlimitedLifetimeRecordsDeriveNoDeadlineFromTask(t *testing.T) {
	directory := preparedUnlimitedTask(t)
	owner, err := ownerlease.Acquire(t.Context(), t, directory.AcquireLifetimeOwner)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, owner.Release()) })
	intent, err := directory.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeCgroupV2, Assurance: lifetimerecord.LifetimeAssuranceExact, ScopePlan: "unlimited-test-plan", BootID: "test-boot"})
	testassert.Must(t, err)
	registration, err := directory.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{ScopeKind: lifetimerecord.LifetimeScopeCgroupV2, Assurance: lifetimerecord.LifetimeAssuranceExact, ScopeID: "/sys/fs/cgroup/unlimited-test", BootID: "test-boot"})
	testassert.Must(t, err)
	if !intent.Unlimited || intent.Deadline != "" || !registration.Unlimited || registration.Deadline != "" {
		t.Fatal("lifetime records invented a finite execution deadline")
	}
	_, _, err = directory.PreparedRecords()
	testassert.Must(t, err)
}

func TestUnlimitedLifetimeReaderRejectsConflictingFiniteProjection(t *testing.T) {
	directory := preparedUnlimitedTask(t)
	owner, err := ownerlease.Acquire(t.Context(), t, directory.AcquireLifetimeOwner)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, owner.Release()) })
	intent, err := directory.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "pg:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", BootID: "test-boot"})
	testassert.Must(t, err)
	intent.Unlimited, intent.Deadline = false, time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)
	data, err := controlrecord.MarshalCanonical(intent)
	testassert.Must(t, err)
	testassert.Must(t, os.WriteFile(filepath.Join(directory.Dir, lifetimepath.Directory, lifetimepath.IntentName), data, 0o600))
	if _, err := directory.ReadLifetimeIntent(); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("conflicting execution projection: %v", err)
	}
}
