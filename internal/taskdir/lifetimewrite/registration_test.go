package lifetimewrite_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

func TestTaskLifetimeRegistrationPostLinkErrorRequiresExactReplay(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, owner.Release()) })
	deadline := time.Now().Add(time.Minute).UTC()
	facts := lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   "process-group:post-link",
		BootID:    "boot-token",
		Deadline:  deadline,
	}
	lifetimefixture.Intent(t, td, lifetimefacts.LifetimeIntentFacts{
		ScopeKind: facts.ScopeKind,
		Assurance: facts.Assurance,
		ScopePlan: "process-group-plan-post-link",
		BootID:    facts.BootID,
		Deadline:  deadline,
	})

	store.SetFaultInjector(stagefixture.Track(lifetimepath.RegistrationName, "post-link"))
	if _, err = td.RecordLifetimeRegistration(facts); err == nil {
		t.Fatal("post-link registration fault was not reported")
	}
	store.SetFaultInjector(nil)
	winner, err := td.ReadLifetimeRegistration()
	testassert.Must(t, err)
	replayed, err := td.RecordLifetimeRegistration(facts)
	testassert.Must(t, err)
	if replayed.ScopeID != winner.ScopeID || replayed.CreatedAt != winner.CreatedAt {
		t.Fatalf("registration replay changed winner: first=%+v replay=%+v", winner, replayed)
	}
}

func TestTaskLifetimeWorkerPostLinkErrorRequiresExactReplay(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, owner.Release()) })
	deadline := time.Now().Add(time.Minute).UTC()
	lifetimefixture.Intent(t, td, lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "process-group:worker-post-link",
		BootID:    "worker-post-link-boot",
		Deadline:  deadline,
	})
	lifetimefixture.Registration(t, td, lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   "process-group:worker-post-link",
		BootID:    "worker-post-link-boot",
		Deadline:  deadline,
	})
	facts := lifetimefacts.LifetimeWorkerFacts{PID: 404, ProcessStart: "worker-post-link-start", BootID: "worker-post-link-boot"}
	fault := stagefixture.Track(lifetimepath.WorkerName, "post-link")
	store.SetFaultInjector(fault)
	if _, err = td.RecordLifetimeWorker(facts); !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("worker post-link error = %v, want uncertain durability", err)
	}
	winner, err := td.ReadLifetimeWorker()
	testassert.Must(t, err)
	store.SetFaultInjector(nil)
	replayed, err := td.RecordLifetimeWorker(facts)
	testassert.Must(t, err)
	if !reflect.DeepEqual(replayed, winner) {
		t.Fatalf("worker replay changed winner: first=%+v replay=%+v", winner, replayed)
	}
}

func TestLifetimeRegistrationRequiresIntentForNewWrites(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	deadline := time.Now().Add(time.Minute).UTC()
	_, err := td.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeCgroupV2,
		Assurance: lifetimerecord.LifetimeAssuranceExact,
		ScopeID:   "/sys/fs/cgroup/delegate-test",
		BootID:    "boot-token",
		Deadline:  deadline,
	})
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("registration without intent error = %v, want missing intent", err)
	}
}

func TestLifetimeWorkerRequiresRegistrationAndIsCreateOnce(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	if _, err := td.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{PID: 123, ProcessStart: "native:1", BootID: "boot-token"}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("worker without registration error = %v, want missing registration", err)
	}
	deadline := time.Now().Add(time.Minute).UTC()
	lifetimefixture.Intent(t, td, lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "process-group-plan-v1",
		BootID:    "boot-token",
		Deadline:  deadline,
	})
	lifetimefixture.Registration(t, td, lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   "process-group:worker",
		BootID:    "boot-token",
		Deadline:  deadline,
	})
	first, err := td.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{PID: 123, ProcessStart: "native:1", BootID: "boot-token"})
	testassert.Must(t, err)
	replay, err := td.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{PID: 123, ProcessStart: "native:1", BootID: "boot-token"})
	testassert.Must(t, err)
	if *replay != *first {
		t.Fatalf("worker replay changed winner: first=%+v replay=%+v", first, replay)
	}
	if _, err = td.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{PID: 124, ProcessStart: "native:2", BootID: "boot-token"}); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("conflicting worker error = %v, want identity mismatch", err)
	}
	path := filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.WorkerName)
	data, err := os.ReadFile(path)
	testassert.Must(t, err)
	var tampered lifetimerecord.LifetimeWorkerRecord
	testassert.Must(t, controlrecord.DecodeStrict(data, &tampered))
	tampered.RegistrationSHA256 = taskdigest.ComputeSHA256([]byte("other-registration"))
	data, err = controlrecord.MarshalCanonical(tampered)
	testassert.Must(t, err)
	testassert.Must(t, os.WriteFile(path, data, 0o600))
	if _, err = td.ReadLifetimeWorker(); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("tampered worker digest error = %v, want identity mismatch", err)
	}
}
