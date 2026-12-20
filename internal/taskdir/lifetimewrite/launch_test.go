package lifetimewrite_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/lifetime/launchset"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/launchinventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

func TestLifetimeLaunchesRequireContiguousSequence(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, owner.Release()) }()
	deadline := time.Now().Add(time.Minute).UTC()
	lifetimefixture.Intent(t, td, lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "process-group-plan-v1",
		BootID:    "boot-token",
		Deadline:  deadline,
	})
	_, err = td.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   "process-group:test",
		BootID:    "boot-token",
		Deadline:  deadline,
	})
	testassert.Must(t, err)
	_, err = td.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{Sequence: 2, PID: 102, ProcessStart: "native:start", PGID: 102})
	testassert.Must(t, err)
	if _, err = td.ReadLifetimeLaunches(); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("sequence gap error = %v, want identity mismatch", err)
	}
}

func TestLifetimeLaunchWriterRejectsSharedLimitBeforeCreatingRecord(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, owner.Release()) }()
	deadline := time.Now().Add(time.Minute).UTC()
	lifetimefixture.Intent(t, td, lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "process-group-plan-limit",
		BootID:    "boot-token",
		Deadline:  deadline,
	})
	_, err = td.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   "process-group:limit",
		BootID:    "boot-token",
		Deadline:  deadline,
	})
	testassert.Must(t, err)

	sequence := launchset.MaxLifetimeLaunches + 1
	_, err = td.RecordLifetimeLaunch(lifetimefacts.LifetimeLaunchFacts{
		Sequence: sequence, PID: 1065, ProcessStart: "native:start", PGID: 1065,
	})
	if !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("overflow write error = %v, want evidence fault", err)
	}
	if _, statErr := os.Stat(filepath.Join(td.Dir, lifetimepath.Directory, launchinventory.TaskName(sequence))); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("overflow launch record exists: %v", statErr)
	}
}
