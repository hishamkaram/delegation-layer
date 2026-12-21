package taskdir

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/retention"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
	"github.com/hishamkaram/delegation-layer/internal/task/sessionclaim"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/connectorfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/disappearance"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/leasefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retentionpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retirementfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stopinventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submitfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/retirementfault"

	"golang.org/x/sys/unix"
)

const retirementConversation = "retention-chain"

// reclaimTestLimit covers every entry a single-task test creates in one pass.
const (
	reclaimTestLimit  = 32
	reclaimTestBudget = time.Minute
)

func retentionStore(t *testing.T) *Store {
	t.Helper()
	s := storefixture.Open(t, InitStore)
	testassert.Must(t, s.EnableTaskRetentionContext(t.Context()))
	return s
}

func futureCutoff() time.Time { return time.Now().Add(time.Hour) }

// publishedRetirementTask is sealed, natively closed and published.
func publishedRetirementTask(t *testing.T, td *TaskDir) {
	t.Helper()
	executionfixture.Seal(t, td)
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredNative)
	executionfixture.Collect(t, td.Collect)
}

func neverStartedRetirementTask(t *testing.T, td *TaskDir) {
	t.Helper()
	proven, _, err := td.FenceUnlaunchedTaskContext(t.Context())
	testassert.Must(t, err)
	if !proven {
		t.Fatal("never-started fixture was not fenced")
	}
}

func sessionRetirementTask(t *testing.T, s *Store) *TaskDir {
	t.Helper()
	req, meta, brief := taskfixture.Input(t, s.RootID)
	predecessor, err := randomid.NewTaskID()
	testassert.Must(t, err)
	req.PriorSession = &taskspec.PriorSession{Provider: req.Provider, ConversationID: retirementConversation, PredecessorTaskID: predecessor}
	td, err := s.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	testassert.Must(t, td.ClaimSession(req.Provider, retirementConversation))
	return td
}

func releasedSessionTask(t *testing.T, s *Store) *TaskDir {
	t.Helper()
	td := sessionRetirementTask(t, s)
	executionfixture.Seal(t, td)
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredNative)
	outcome := executionfixture.Collect(t, td.Collect)
	testassert.Must(t, td.ReleaseSession(handoffProvider, retirementConversation, outcome.EvidenceSHA256))
	return td
}

func requireRetired(t *testing.T, s *Store, id string, publication taskretirement.TaskRetirementPublication) *taskretirement.TaskRetirementRecord {
	t.Helper()
	testfiles.RequireAbsent(t, filepath.Join(s.Root, "tasks", id))
	if _, err := os.Lstat(retentionpath.Entry(s.Root, id)); err != nil {
		t.Fatalf("retired directory is not in trash: %v", err)
	}
	record, err := s.ReadTaskRetirementContext(t.Context(), id)
	testassert.Must(t, err)
	if record == nil || record.Publication != publication {
		t.Fatalf("retirement record = %+v, want publication %s", record, publication)
	}
	return record
}

func requireNotRetired(t *testing.T, s *Store, id string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(s.Root, "tasks", id)); err != nil {
		t.Fatalf("refused task directory changed: %v", err)
	}
	record, err := s.ReadTaskRetirementContext(t.Context(), id)
	testassert.Must(t, err)
	if record != nil {
		t.Fatalf("refused task has a retirement record: %+v", record)
	}
}

func TestRetirementRequiresActivatedFeature(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	publishedRetirementTask(t, td)
	_, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
	if !errors.Is(err, ErrTaskRetentionInactive) {
		t.Fatalf("retire without feature = %v, want %v", err, ErrTaskRetentionInactive)
	}
	requireNotRetired(t, s, td.TaskID)
	testassert.Must(t, s.EnableTaskRetentionContext(t.Context()))
	before := testfiles.Read(t, filepath.Join(s.Root, "root.json"))
	testassert.Must(t, s.EnableTaskRetentionContext(t.Context()))
	if !bytes.Equal(before, testfiles.Read(t, filepath.Join(s.Root, "root.json"))) {
		t.Fatal("repeated activation rewrote root.json")
	}
	features, err := s.ConnectorFeaturesContext(t.Context())
	testassert.Must(t, err)
	if !reflect.DeepEqual(features, []string{rootfeature.TaskRetentionFeature}) {
		t.Fatalf("root features = %v", features)
	}
}

func TestRetirementAcceptsEveryProvenClass(t *testing.T) {
	cases := map[string]struct {
		prepare     func(*testing.T, *Store) *TaskDir
		publication taskretirement.TaskRetirementPublication
		session     bool
	}{
		"published": {func(t *testing.T, s *Store) *TaskDir {
			td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
			publishedRetirementTask(t, td)
			return td
		}, taskretirement.TaskRetirementCommitted, false},
		"closed unsealed": {func(t *testing.T, s *Store) *TaskDir {
			td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
			recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredRecovered)
			return td
		}, taskretirement.TaskRetirementUnpublished, false},
		"never started": {func(t *testing.T, s *Store) *TaskDir {
			td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
			neverStartedRetirementTask(t, td)
			return td
		}, taskretirement.TaskRetirementNeverStarted, false},
		"released successor": {releasedSessionTask, taskretirement.TaskRetirementCommitted, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := retentionStore(t)
			td := tc.prepare(t, s)
			guard := &retirementfixture.Guard{}
			decision, err := s.AssessTaskRetirementContext(t.Context(), td.TaskID, futureCutoff(), guard)
			testassert.Must(t, err)
			if !decision.Eligible {
				t.Fatalf("assessment = %+v, want eligible", decision)
			}
			result, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), guard)
			testassert.Must(t, err)
			if !result.Decision.Eligible || !result.Retired || !result.CleanupPending || result.Resumed {
				t.Fatalf("retirement = %+v", result)
			}
			record := requireRetired(t, s, td.TaskID, tc.publication)
			if (record.SessionReleaseSHA256 != "") != tc.session {
				t.Fatalf("session release attestation = %q, want present=%t", record.SessionReleaseSHA256, tc.session)
			}
			reclaimed, err := s.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, reclaimTestBudget)
			testassert.Must(t, err)
			if !reflect.DeepEqual(reclaimed.Reclaimed, []string{td.TaskID}) || len(reclaimed.Pending) != 0 {
				t.Fatalf("reclaim = %+v", reclaimed)
			}
			testfiles.RequireAbsent(t, retentionpath.Entry(s.Root, td.TaskID))
			again, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), guard)
			testassert.Must(t, err)
			if !again.Retired || again.CleanupPending || again.Resumed {
				t.Fatalf("idempotent rerun = %+v", again)
			}
		})
	}
}

func TestRetirementRefusesEachTaskStorageExclusion(t *testing.T) {
	queueRow := retirementfixture.Clear()
	queueRow.QueueRow = retention.ObservationPresent
	cases := map[string]struct {
		prepare func(*testing.T, *Store) *TaskDir
		cutoff  func() time.Time
		guard   *retirementfixture.Guard
		want    retention.Reason
	}{
		"open lifetime": {func(t *testing.T, s *Store) *TaskDir {
			td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
			recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureOpen)
			return td
		}, futureCutoff, &retirementfixture.Guard{}, retention.ReasonClosureUnproven},
		"prepared only": {func(t *testing.T, s *Store) *TaskDir { return taskfixture.Prepared(t, s.RootID, s.CreateTask) }, futureCutoff, &retirementfixture.Guard{}, retention.ReasonClosureUnproven},
		"sealed unpublished": {func(t *testing.T, s *Store) *TaskDir {
			td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
			executionfixture.Seal(t, td)
			recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredNative)
			return td
		}, futureCutoff, &retirementfixture.Guard{}, retention.ReasonCollectRequired},
		"too recent": {func(t *testing.T, s *Store) *TaskDir {
			td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
			publishedRetirementTask(t, td)
			return td
		}, func() time.Time { return time.Now().Add(-time.Hour) }, &retirementfixture.Guard{}, retention.ReasonTooRecent},
		"unreleased claim": {func(t *testing.T, s *Store) *TaskDir {
			td := sessionRetirementTask(t, s)
			publishedRetirementTask(t, td)
			return td
		}, futureCutoff, &retirementfixture.Guard{}, retention.ReasonSessionReleasePending},
		"external queue row": {func(t *testing.T, s *Store) *TaskDir {
			td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
			publishedRetirementTask(t, td)
			return td
		}, futureCutoff, &retirementfixture.Guard{Facts: &queueRow}, retention.ReasonQueueRowPresent},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := retentionStore(t)
			td := tc.prepare(t, s)
			decision, err := s.AssessTaskRetirementContext(t.Context(), td.TaskID, tc.cutoff(), tc.guard)
			testassert.Must(t, err)
			if decision != retention.Refused(tc.want) {
				t.Fatalf("assessment = %+v, want %s", decision, tc.want)
			}
			result, err := s.RetireTaskContext(t.Context(), td.TaskID, tc.cutoff(), tc.guard)
			testassert.Must(t, err)
			if result.Decision != retention.Refused(tc.want) || result.Retired {
				t.Fatalf("retirement = %+v, want refusal %s", result, tc.want)
			}
			requireNotRetired(t, s, td.TaskID)
		})
	}
}

func TestRetirementRefusesWhileAnotherOwnerHoldsTheTask(t *testing.T) {
	s := retentionStore(t)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	publishedRetirementTask(t, td)
	holder, err := s.OpenTask(td.TaskID)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, holder.Close()) }()
	testassert.Must(t, holder.runLock.LockEXNonblocking())
	result, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
	testassert.Must(t, err)
	if result.Decision != retention.Refused(retention.ReasonOwnerBusy) {
		t.Fatalf("busy retirement = %+v", result)
	}
	testassert.Must(t, holder.runLock.Unlock())
	requireNotRetired(t, s, td.TaskID)
}

// Retirement cannot be undone, so it commits only after the publication
// records it decided on are proven durable, and a failed proof returns no
// decision. Assessing the same task, started or never started, issues no
// proof at all: not of the task, its refusal or its closure.
func TestRetirementProvesTheTaskRecordsItDecidesOn(t *testing.T) {
	s := retentionStore(t)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	publishedRetirementTask(t, td)
	unstarted := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	neverStartedRetirementTask(t, unstarted)
	guard := &retirementfixture.Guard{}

	for _, assessed := range []*TaskDir{td, unstarted} {
		fault := &prooffixture.EveryProofFault{}
		s.SetFaultInjector(fault)
		decision, err := s.AssessTaskRetirementContext(t.Context(), assessed.TaskID, futureCutoff(), guard)
		s.SetFaultInjector(nil)
		if err != nil || !decision.Eligible || len(fault.Proofs()) != 0 {
			t.Fatalf("assessment = %+v, %v with proofs %v; want eligible and no proof", decision, err, fault.Proofs())
		}
	}

	s.SetFaultInjector(prooffixture.FailRecords(td.Dir))
	result, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), guard)
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || result.Retired || result.Decision != (retention.Decision{}) {
		t.Fatalf("retirement over unproven task records = %+v, %v; want uncertain durability and no decision", result, err)
	}
	requireNotRetired(t, s, td.TaskID)
	result, err = s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), guard)
	if err != nil || !result.Retired {
		t.Fatalf("retirement after the proof succeeds = %+v, %v", result, err)
	}
	requireRetired(t, s, td.TaskID, taskretirement.TaskRetirementCommitted)
}

// A denied read proves neither a bad publication nor a bad release. Restore
// access without replacing the evidence and retire the same task.
func TestRetirementKeepsTerminalReadFault(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read a mode-zero file")
	}
	for _, name := range []string{"outcome.json", "provider.exit", "provider.start", "result.txt"} {
		t.Run(name, func(t *testing.T) {
			s := retentionStore(t)
			td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
			publishedRetirementTask(t, td)
			checkRetirementReadFault(t, s, td, filepath.Join(td.Dir, name))
		})
	}
	t.Run("budget release witness", func(t *testing.T) {
		s := retentionStore(t)
		td := budgetReleasedRetirementTask(t, s)
		checkRetirementReadFault(t, s, td, filepath.Join(td.Dir, stopDirectory, "budget"+stopinventory.ObservedSuffix))
	})
}

func checkRetirementReadFault(t *testing.T, s *Store, td *TaskDir, path string) {
	t.Helper()
	cutoff, guard := futureCutoff(), &retirementfixture.Guard{}
	testassert.Must(t, os.Chmod(path, 0))
	fault := &prooffixture.EveryProofFault{}
	s.SetFaultInjector(fault)
	decision, err := s.AssessTaskRetirementContext(t.Context(), td.TaskID, cutoff, guard)
	s.SetFaultInjector(nil)
	if !errors.Is(err, os.ErrPermission) || decision.Eligible || len(fault.Proofs()) != 0 {
		t.Errorf("assessment = %+v, %v with proofs %v, want permission fault without proofs", decision, err, fault.Proofs())
	}
	result, err := s.RetireTaskContext(t.Context(), td.TaskID, cutoff, guard)
	if !errors.Is(err, os.ErrPermission) || result.Retired || result.Decision != (retention.Decision{}) {
		t.Errorf("retirement = %+v, %v, want permission fault without decision", result, err)
	}
	requireNotRetired(t, s, td.TaskID)
	testassert.Must(t, os.Chmod(path, 0o600))
	result, err = s.RetireTaskContext(t.Context(), td.TaskID, cutoff, guard)
	if err != nil || !result.Retired || result.Resumed {
		t.Fatalf("retirement after restoring read access = %+v, %v", result, err)
	}
	requireRetired(t, s, td.TaskID, taskretirement.TaskRetirementCommitted)
}

// A persistent denial fails at prepared-set validation. Deny the later
// reopens only, after reading the winner under the same leases.
func TestRetirementKeepsSealDependencyReopenFault(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read a mode-zero file")
	}
	s := retentionStore(t)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	publishedRetirementTask(t, td)
	ctx := t.Context()
	testassert.Must(t, s.maintLock.LockSHNonblockingContext(ctx))
	err := td.withTaskObservationExclusionContext(ctx, false, false, func() error {
		_, meta, spec, metaHash, err := td.loadAndValidatePreparedSetContext(ctx)
		if err != nil {
			return err
		}
		outcome, err := td.readWinnerContext(ctx, meta, spec, metaHash, ObserveControlReads)
		if err != nil {
			return err
		}
		for _, name := range []string{"provider.start", "brief.md", "task.json", "meta.json"} {
			path := filepath.Join(td.Dir, name)
			if err = os.Chmod(path, 0); err != nil {
				return err
			}
			publication, _, readErr := td.publishedRetirementContext(ctx, meta, spec, metaHash, outcome, &retirementCandidate{})
			if !errors.Is(readErr, os.ErrPermission) || publication != retention.PublicationUnknown {
				t.Errorf("publication after denied %s reopen = %v, %v", name, publication, readErr)
			}
			if err = os.Chmod(path, 0o600); err != nil {
				return err
			}
		}
		return nil
	})
	testassert.Must(t, errors.Join(err, s.maintLock.Unlock()))
	result, err := s.RetireTaskContext(ctx, td.TaskID, futureCutoff(), &retirementfixture.Guard{})
	if err != nil || !result.Retired {
		t.Fatalf("retirement after restoring access = %+v, %v", result, err)
	}
}

func TestRetirementAssessmentIsPassive(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	published := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	publishedRetirementTask(t, published)
	sealed := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	executionfixture.Seal(t, sealed)
	recordHandoffLifetime(t, sealed, lifetimeclosure.LifetimeClosureRegisteredNative)
	claimant := sessionRetirementTask(t, s)
	publishedRetirementTask(t, claimant)
	before := testfiles.Snapshot(t, s.Root)
	// A sync leaves the tree unchanged, so every proof is also counted.
	fault := &prooffixture.EveryProofFault{}
	s.SetFaultInjector(fault)
	t.Cleanup(func() { s.SetFaultInjector(nil) })
	for _, td := range []*TaskDir{published, sealed, claimant} {
		if _, err := s.AssessTaskRetirementContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{}); err != nil {
			t.Fatal(err)
		}
	}
	if len(fault.Proofs()) != 0 {
		t.Fatalf("assessment issued proofs: %v", fault.Proofs())
	}
	if after := testfiles.Snapshot(t, s.Root); !reflect.DeepEqual(before, after) {
		t.Fatalf("assessment changed the state root:\nbefore=%v\nafter=%v", before, after)
	}
}

func TestRetirementAssessmentRetainsMaintenanceUntilTaskRelease(t *testing.T) {
	for _, lock := range []string{".run.lock", ".admission.lock"} {
		t.Run(lock, func(t *testing.T) { testAssessmentRelease(t, lock) })
	}
}

func testAssessmentRelease(t *testing.T, lock string) {
	t.Helper()
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	publishedRetirementTask(t, td)
	peer, err := OpenStore(s.Root)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, peer.Close()) })
	s.SetFaultInjector(&leasefixture.Unlock{Name: lock, Failure: unix.EIO})
	var retained *ConnectorTaskCleanupError
	t.Cleanup(func() {
		s.SetFaultInjector(nil)
		if retained != nil {
			testassert.Must(t, retained.Release())
		}
	})
	_, err = s.AssessTaskRetirementContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
	if !errors.Is(err, unix.EIO) || !errors.As(err, &retained) || retained.RetainedStore() != s {
		t.Fatalf("unresolved assessment cleanup = %v", err)
	}
	if err = peer.maintLock.LockEXNonblockingContext(t.Context()); !errors.Is(err, task.ErrLockBusy) {
		if err == nil {
			testassert.Must(t, peer.maintLock.Unlock())
		}
		t.Fatalf("maintenance crossed an unresolved assessment release: %v", err)
	}
	s.SetFaultInjector(nil)
	testassert.Must(t, retained.Release())
	testassert.Must(t, peer.maintLock.LockEXNonblockingContext(t.Context()))
	testassert.Must(t, peer.maintLock.Unlock())
}

func TestRetirementFencesTheIDForCreationAndLaunch(t *testing.T) {
	s := retentionStore(t)
	req, meta, brief := taskfixture.Input(t, s.RootID)
	meta.SupervisorConfig.ClientExecutable = "/fake/pueue"
	meta.SupervisorConfig.ClientSHA256 = taskdigest.ComputeSHA256([]byte("client"))
	meta.SupervisorConfig.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("resolved"))
	td, err := s.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, td.Close()) }()
	neverStartedRetirementTask(t, td)
	_, err = s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
	testassert.Must(t, err)
	// The exact same specification would otherwise be accepted idempotently.
	recreated, err := s.CreateTask(req.TaskID, req, brief, meta)
	if !errors.Is(err, taskretirement.ErrTaskPruned) {
		if recreated != nil {
			testassert.Must(t, recreated.Close())
		}
		t.Fatalf("recreating a retired ID = %v, want %v", err, taskretirement.ErrTaskPruned)
	}
	testfiles.RequireAbsent(t, filepath.Join(s.Root, "tasks", req.TaskID))
	if _, err = s.OpenTask(req.TaskID); !errors.Is(s.ClassifyTaskAbsence(t.Context(), req.TaskID, err), taskretirement.ErrTaskPruned) {
		t.Fatalf("retired task absence = %v", err)
	}
}

func TestClassifyTaskAbsenceRequiresAValidRecordAndAbsentDirectory(t *testing.T) {
	s := retentionStore(t)
	unknown := taskfixture.ID(t)
	cause := os.ErrNotExist
	if got := s.ClassifyTaskAbsence(t.Context(), unknown, cause); !errors.Is(got, cause) || errors.Is(got, taskretirement.ErrTaskPruned) {
		t.Fatalf("never-created task = %v, want unchanged", got)
	}
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	publishedRetirementTask(t, td)
	fault := &retirementfault.Persistent{RenameErr: errors.New("injected rename failure")}
	s.SetFaultInjector(fault)
	_, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
	s.SetFaultInjector(nil)
	if !errors.Is(err, fault.RenameErr) {
		t.Fatalf("interrupted retirement = %v", err)
	}
	if got := s.ClassifyTaskAbsence(t.Context(), td.TaskID, cause); !errors.Is(got, cause) || errors.Is(got, taskretirement.ErrTaskPruned) {
		t.Fatalf("present directory with record = %v, want unchanged", got)
	}
	if err = td.RequireTaskLaunchPermissionContext(t.Context()); !errors.Is(err, taskretirement.ErrTaskPruned) {
		t.Fatalf("launch permission with retirement record = %v, want %v", err, taskretirement.ErrTaskPruned)
	}
	testfiles.Write(t, retentionpath.Record(s.Root, td.TaskID), []byte("{"))
	testassert.Must(t, os.Rename(filepath.Join(s.Root, "tasks", td.TaskID), filepath.Join(t.TempDir(), "moved")))
	got := s.ClassifyTaskAbsence(t.Context(), td.TaskID, cause)
	if !errors.Is(got, cause) || !errors.Is(got, task.ErrEvidenceFault) || errors.Is(got, taskretirement.ErrTaskPruned) || disappearance.Only(got) {
		t.Fatalf("unreadable record = %v, want the absence joined to an evidence fault", got)
	}
}

func reopenRetentionStore(t *testing.T, s *Store) *Store {
	t.Helper()
	root := s.Root
	testassert.Must(t, s.Close())
	reopened, err := OpenStore(root)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reopened.Close()) })
	return reopened
}

func TestRetirementFaultsResumeThroughTheProductionStore(t *testing.T) {
	injected := errors.New("injected retirement fault")
	cases := map[string]struct {
		fault       func(*Store) *retirementfault.Persistent
		recorded    bool
		moved       bool
		wantResumed bool
	}{
		"record link": {func(*Store) *retirementfault.Persistent { return &retirementfault.Persistent{LinkErr: injected} }, false, false, false},
		"rename":      {func(*Store) *retirementfault.Persistent { return &retirementfault.Persistent{RenameErr: injected} }, true, false, true},
		"tasks barrier": {func(s *Store) *retirementfault.Persistent {
			return &retirementfault.Persistent{Barrier: filepath.Join(s.Root, "tasks"), BarrierErr: injected}
		}, true, true, false},
		"trash barrier": {func(s *Store) *retirementfault.Persistent {
			return &retirementfault.Persistent{Barrier: retentionpath.Removed(s.Root), BarrierErr: injected}
		}, true, true, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := retentionStore(t)
			td := releasedSessionTask(t, s)
			id := td.TaskID
			s.SetFaultInjector(tc.fault(s))
			_, err := s.RetireTaskContext(t.Context(), id, futureCutoff(), &retirementfixture.Guard{})
			s.SetFaultInjector(nil)
			if !errors.Is(err, injected) {
				t.Fatalf("faulted retirement = %v", err)
			}
			record, err := s.ReadTaskRetirementContext(t.Context(), id)
			testassert.Must(t, err)
			if (record != nil) != tc.recorded {
				t.Fatalf("record after fault = %+v, want present=%t", record, tc.recorded)
			}
			_, movedErr := os.Lstat(retentionpath.Entry(s.Root, id))
			if (movedErr == nil) != tc.moved {
				t.Fatalf("trash after fault = %v, want moved=%t", movedErr, tc.moved)
			}
			reopened := reopenRetentionStore(t, s)
			result, err := reopened.RetireTaskContext(t.Context(), id, futureCutoff(), &retirementfixture.Guard{})
			testassert.Must(t, err)
			if !result.Retired || !result.CleanupPending || result.Resumed != tc.wantResumed {
				t.Fatalf("rerun = %+v, want resumed=%t", result, tc.wantResumed)
			}
			requireRetired(t, reopened, id, taskretirement.TaskRetirementCommitted)
			again, err := reopened.RetireTaskContext(t.Context(), id, futureCutoff(), &retirementfixture.Guard{})
			testassert.Must(t, err)
			if !again.Retired || again.Resumed || !again.CleanupPending {
				t.Fatalf("idempotent rerun = %+v", again)
			}
		})
	}
}

func TestRetirementWithholdsResultUntilResumeProvesTheRename(t *testing.T) {
	for name, alreadyMoved := range map[string]bool{"before rename": false, "after rename": true} {
		t.Run(name, func(t *testing.T) {
			s := retentionStore(t)
			id := releasedSessionTask(t, s).TaskID
			injected := errors.New("interrupted retirement")
			first := &retirementfault.Persistent{RenameErr: injected}
			if alreadyMoved {
				first = &retirementfault.Persistent{Barrier: filepath.Join(s.Root, "tasks"), BarrierErr: injected}
			}
			s.SetFaultInjector(first)
			if _, err := s.RetireTaskContext(t.Context(), id, futureCutoff(), &retirementfixture.Guard{}); !errors.Is(err, injected) {
				t.Fatalf("retirement interruption = %v", err)
			}
			record, err := s.ReadTaskRetirementContext(t.Context(), id)
			testassert.Must(t, err)
			if record == nil {
				t.Fatal("retirement must have a recorded predecessor")
			}
			reopened := reopenRetentionStore(t, s)
			reopened.SetFaultInjector(&retirementfault.Persistent{Barrier: retentionpath.Removed(reopened.Root), BarrierErr: unix.EIO})
			result, err := reopened.RetireTaskContext(t.Context(), id, futureCutoff(), &retirementfixture.Guard{})
			if !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, unix.EIO) || result != (RetirementResult{TaskID: id}) {
				t.Fatalf("resume with unproven rename = %+v, %v", result, err)
			}
			reopened.SetFaultInjector(nil)
			result, err = reopened.RetireTaskContext(t.Context(), id, futureCutoff(), &retirementfixture.Guard{})
			testassert.Must(t, err)
			if !result.Retired || !result.CleanupPending || result.Resumed {
				t.Fatalf("retry should only prove the existing rename: %+v", result)
			}
			requireRetired(t, reopened, id, taskretirement.TaskRetirementCommitted)
		})
	}
}

func TestRetirementMissingTaskKeepsTrashReadFault(t *testing.T) {
	s := retentionStore(t)
	trash := retentionpath.Removed(s.Root)
	testassert.Must(t, os.MkdirAll(trash, 0o700))
	testassert.Must(t, os.Chmod(trash, 0o755))
	id := strings.Repeat("a", 32)
	_, err := s.RetireTaskContext(t.Context(), id, futureCutoff(), &retirementfixture.Guard{})
	if !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, os.ErrNotExist) || task.RecordAbsent(err) {
		t.Fatalf("missing task hid unsafe trash: %v", err)
	}
	testassert.Must(t, os.Chmod(trash, 0o700))
	if _, err = s.RetireTaskContext(t.Context(), id, futureCutoff(), &retirementfixture.Guard{}); !task.RecordAbsent(err) {
		t.Fatalf("missing task with readable trash = %v", err)
	}
}

// A later task's failed proof must not erase the callable cleanup owner of an
// earlier conflicting retirement. Release through the projected handle, with
// the original handle retained for cleanup on assertion failure.
func TestRetirementAggregateKeepsConflictingTaskCleanupOwner(t *testing.T) {
	s := retentionStore(t)
	id := releasedSessionTask(t, s).TaskID
	testassert.Must(t, os.MkdirAll(retentionpath.Entry(s.Root, id), 0o700))
	fault := &leasefixture.Unlock{Name: ".run.lock", Failure: unix.EIO}
	s.SetFaultInjector(fault)
	var original *ConnectorTaskCleanupError
	t.Cleanup(func() {
		s.SetFaultInjector(nil)
		if original != nil {
			testassert.Must(t, original.Release())
		}
	})
	_, err := s.RetireTaskContext(t.Context(), id, futureCutoff(), &retirementfixture.Guard{})
	if !errors.As(err, &original) || original.RetainedStore() != s || !errors.Is(err, taskretirement.ErrTaskRetirementConflict) || !errors.Is(err, unix.EIO) {
		t.Fatalf("conflicting retirement with pending release = %v", err)
	}
	s.SetFaultInjector(nil)
	aggregate := prooferr.JoinOutcome(err, prooferr.ErrUncertainDurability)
	var retained *ConnectorTaskCleanupError
	if !errors.As(aggregate, &retained) || retained != original || retained.RetainedStore() != s || !CleanupRetainsStore(aggregate, s) {
		t.Fatalf("aggregate lost the cleanup owner: %v", aggregate)
	}
	if errors.Is(aggregate, taskretirement.ErrTaskRetirementConflict) || !errors.Is(aggregate, prooferr.ErrUncertainDurability) || !errors.Is(aggregate, unix.EIO) {
		t.Fatalf("aggregate exposed a competing verdict or lost a cause: %v", aggregate)
	}
	testassert.Must(t, retained.Release())
	if CleanupRetainsStore(aggregate, s) {
		t.Fatal("settled cleanup retains the store")
	}
}

// stopWriterGate pauses an existing-task writer at its first directory
// barrier, before it reaches the task directory component.
type stopWriterGate struct {
	faultfixture.BaseFaultInjector
	tasks   string
	once    sync.Once
	reached chan struct{}
	release chan struct{}
}

func (g *stopWriterGate) OnDirBarrier(path string) error {
	if path == g.tasks {
		g.once.Do(func() {
			close(g.reached)
			<-g.release
		})
	}
	return nil
}

func TestRetirementExistingTaskWriterNeverRecreatesTheDirectory(t *testing.T) {
	s := retentionStore(t)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	neverStartedRetirementTask(t, td)
	gate := &stopWriterGate{tasks: filepath.Join(s.Root, "tasks"), reached: make(chan struct{}), release: make(chan struct{})}
	s.SetFaultInjector(gate)
	requestID := taskfixture.ID(t)
	writer := make(chan error, 1)
	go func() {
		_, err := td.PrepareStopContext(context.Background(), requestID, "user", time.Time{})
		writer <- err
	}()
	select {
	case <-gate.reached:
	case err := <-writer:
		s.SetFaultInjector(nil)
		t.Fatalf("stop writer finished before reaching the task directory: %v", err)
	}
	result, retireErr := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
	close(gate.release)
	err := <-writer
	s.SetFaultInjector(nil)
	testassert.Must(t, retireErr)
	if !result.Retired {
		t.Fatalf("retirement under a paused writer = %+v", result)
	}
	if !errors.Is(err, taskretirement.ErrTaskPruned) {
		t.Fatalf("resumed stop writer = %v, want %v", err, taskretirement.ErrTaskPruned)
	}
	testfiles.RequireAbsent(t, filepath.Join(s.Root, "tasks", td.TaskID))
}

// retiredClaimantStore retires one released claimant while a later
// continuation of the same conversation is also released.
func retiredClaimantStore(t *testing.T) (*Store, *TaskDir) {
	t.Helper()
	s := retentionStore(t)
	retired := releasedSessionTask(t, s)
	releasedSessionTask(t, s)
	_, err := s.RetireTaskContext(t.Context(), retired.TaskID, futureCutoff(), &retirementfixture.Guard{})
	testassert.Must(t, err)
	requireRetired(t, s, retired.TaskID, taskretirement.TaskRetirementCommitted)
	return s, retired
}

func TestRetiredClaimantStaysReleasedForItsAttestedRelease(t *testing.T) {
	s, _ := retiredClaimantStore(t)
	successor := sessionRetirementTaskWithoutClaim(t, s)
	testassert.Must(t, successor.ClaimSession(handoffProvider, retirementConversation))
}

func TestRetiredClaimantWithMismatchedAttestationStaysBusy(t *testing.T) {
	s, retired := retiredClaimantStore(t)
	path := retentionpath.Record(s.Root, retired.TaskID)
	var record taskretirement.TaskRetirementRecord
	testassert.Must(t, controlrecord.DecodeStrict(testfiles.Read(t, path), &record))
	record.SessionReleaseSHA256 = taskdigest.ComputeSHA256([]byte("another release"))
	data, err := recordcodec.MarshalControl(record)
	testassert.Must(t, err)
	testfiles.Write(t, path, data)
	successor := sessionRetirementTaskWithoutClaim(t, s)
	if err = successor.ClaimSession(handoffProvider, retirementConversation); !errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("claim with mismatched attestation = %v, want %v", err, task.ErrSessionBusy)
	}
}

func sessionRetirementTaskWithoutClaim(t *testing.T, s *Store) *TaskDir {
	t.Helper()
	req, meta, brief := taskfixture.Input(t, s.RootID)
	predecessor, err := randomid.NewTaskID()
	testassert.Must(t, err)
	req.PriorSession = &taskspec.PriorSession{Provider: req.Provider, ConversationID: retirementConversation, PredecessorTaskID: predecessor}
	td, err := s.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	return td
}

func requireStoreRefusal(t *testing.T, s *Store, id string, want retention.Reason) {
	t.Helper()
	decision, err := s.AssessTaskRetirementContext(t.Context(), id, futureCutoff(), &retirementfixture.Guard{})
	testassert.Must(t, err)
	if decision != retention.Refused(want) {
		t.Fatalf("assessment = %+v, want %s", decision, want)
	}
	result, err := s.RetireTaskContext(t.Context(), id, futureCutoff(), &retirementfixture.Guard{})
	testassert.Must(t, err)
	if result.Decision != retention.Refused(want) || result.Retired {
		t.Fatalf("retirement = %+v, want refusal %s", result, want)
	}
	requireNotRetired(t, s, id)
}

func closedUnsealedTask(t *testing.T, s *Store, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, brief []byte) *TaskDir {
	t.Helper()
	td, err := s.CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredRecovered)
	return td
}

// Every binding and evidence exclusion is proven through the production store:
// each gatherer must observe its fact, refuse, and leave no retirement record.
func TestRetirementRefusesBindingAndEvidenceExclusions(t *testing.T) {
	t.Run("gateway origin", func(t *testing.T) {
		s := retentionStore(t)
		root := connectorfixture.Enable(t, s)
		_, err := s.OriginBarrierContext(t.Context(), "gateway", "recovery", "", "generation", root)
		testassert.Must(t, err)
		inventory, err := s.OriginInventoryContext(t.Context(), "gateway", "generation", "", 10, root)
		testassert.Must(t, err)
		_, err = s.OriginReopenContext(t.Context(), "gateway", "recovery", "generation", inventory.CompletenessReceipt, root)
		testassert.Must(t, err)
		req, meta, brief := taskfixture.Input(t, s.RootID)
		project, err := projectdir.Observe(t.Context(), req.CanonicalCwd)
		testassert.Must(t, err)
		req.ConnectorContext = &taskconnector.ConnectorContext{RootToken: root, Project: project}
		req.Origin = &taskorigin.GatewayOrigin{GatewayID: "gateway", AdmissionGeneration: "generation", OperationID: req.TaskID, PrincipalRef: "principal", GatewayRequestSHA256: strings.Repeat("a", 64)}
		td := closedUnsealedTask(t, s, req, meta, brief)
		requireStoreRefusal(t, s, td.TaskID, retention.ReasonGatewayOrigin)
	})
	// Each remote-dependency arm has its own case: a remote binding with an
	// ordinary cwd, and a managed-byte consumer without a remote binding.
	t.Run("remote binding with ordinary cwd", func(t *testing.T) {
		s := retentionStore(t)
		req, meta, brief := taskfixture.Input(t, s.RootID)
		req.Remote = &taskremote.RemoteBinding{StorageLayout: 2, OriginRootID: strings.Repeat("a", 32), IntentSHA256: strings.Repeat("b", 64), InputSHA256: strings.Repeat("c", 64)}
		td := closedUnsealedTask(t, s, req, meta, brief)
		requireStoreRefusal(t, s, td.TaskID, retention.ReasonRemoteDependency)
	})
	t.Run("managed-byte consumer without remote binding", func(t *testing.T) {
		s := retentionStore(t)
		owner, _, _ := taskfixture.Input(t, s.RootID)
		root, err := remotedata.Open(2, s.Root, s.RootID, owner.TaskID, remotedata.Inputs, true)
		testassert.Must(t, err)
		testassert.Must(t, root.Mkdir("workspace", 0o700))
		testassert.Must(t, root.Close())
		req, meta, brief := taskfixture.Input(t, s.RootID)
		req.CanonicalCwd, err = remotedata.InputWorkspace(2, s.Root, s.RootID, owner.TaskID)
		testassert.Must(t, err)
		if req.Remote != nil {
			t.Fatal("consumer fixture has a remote binding")
		}
		td := closedUnsealedTask(t, s, req, meta, brief)
		requireStoreRefusal(t, s, td.TaskID, retention.ReasonRemoteDependency)
	})
	t.Run("workspace binding", func(t *testing.T) {
		s := retentionStore(t)
		req, meta, brief := taskfixture.Input(t, s.RootID)
		req.Workspace = &taskworkspace.WorkspaceBinding{ID: strings.Repeat("d", 32), Reservation: 1, RequestSHA256: taskdigest.ComputeSHA256([]byte("workspace request")), BudgetNanos: req.BudgetNanos}
		td := closedUnsealedTask(t, s, req, meta, brief)
		requireStoreRefusal(t, s, td.TaskID, retention.ReasonWorkspaceBound)
	})
	t.Run("invalid publication", func(t *testing.T) {
		s := retentionStore(t)
		req, meta, brief := taskfixture.Input(t, s.RootID)
		td := closedUnsealedTask(t, s, req, meta, brief)
		testfiles.Write(t, filepath.Join(td.Dir, "result.txt"), []byte("unselected result"))
		requireStoreRefusal(t, s, td.TaskID, retention.ReasonPublicationInvalid)
	})
	t.Run("release digest mismatch", func(t *testing.T) {
		s := retentionStore(t)
		td := releasedSessionTask(t, s)
		path := filepath.Join(s.Root, "sessions", taskdigest.ComputeSHA256([]byte(handoffProvider+":"+retirementConversation)), td.TaskID+".release.json")
		var release sessionclaim.SessionReleaseRecord
		testassert.Must(t, controlrecord.DecodeStrict(testfiles.Read(t, path), &release))
		release.PredecessorEvidenceSHA256 = taskdigest.ComputeSHA256([]byte("another release"))
		data, err := recordcodec.MarshalControl(release)
		testassert.Must(t, err)
		testfiles.Write(t, path, data)
		requireStoreRefusal(t, s, td.TaskID, retention.ReasonSessionReleaseMismatch)
	})
	t.Run("namespace refused", func(t *testing.T) {
		s := retentionStore(t)
		connectorfixture.Enable(t, s)
		req, _, brief := taskfixture.Input(t, s.RootID)
		directory := filepath.Join(s.Root, "tasks", req.TaskID)
		testassert.Must(t, s.mkdirTaskDirectoryContext(t.Context(), directory, nil))
		testassert.Must(t, os.WriteFile(filepath.Join(directory, "brief.md"), brief, 0o600))
		refused, err := s.FencePartialTaskContext(t.Context(), req.TaskID, PartialFenceSelection{OperatorUnattributed: true})
		testassert.Must(t, err)
		if refused.Resolution != "permanently_refused" {
			t.Fatalf("fixture failed to refuse the namespace: %+v", refused)
		}
		requireStoreRefusal(t, s, req.TaskID, retention.ReasonNamespaceRefused)
	})
}

// A retirement barrier whose reopen meets unsafe directory metadata failed as
// a proof: it reports uncertain durability with the metadata as a diagnostic,
// never an evidence fault beside it. Once the mode is restored, the same
// operation completes.
func TestRetirementBarrierUnsafeMetadataIsADiagnosticBesideUncertainty(t *testing.T) {
	t.Run("root upgrade", func(t *testing.T) {
		s := storefixture.Open(t, InitStore)
		s.SetFaultInjector(retirementfault.UnsafeDirectory(s.Root))
		err := s.EnableTaskRetentionContext(t.Context())
		s.SetFaultInjector(nil)
		requireBarrierDiagnostic(t, "root upgrade", err)
		testassert.Must(t, os.Chmod(s.Root, 0o700))
		testassert.Must(t, s.EnableTaskRetentionContext(t.Context()))
	})
	t.Run("task retirement", func(t *testing.T) {
		s := retentionStore(t)
		id := releasedSessionTask(t, s).TaskID
		tasks := filepath.Join(s.Root, "tasks")
		s.SetFaultInjector(retirementfault.UnsafeDirectory(tasks))
		_, err := s.RetireTaskContext(t.Context(), id, futureCutoff(), &retirementfixture.Guard{})
		s.SetFaultInjector(nil)
		requireBarrierDiagnostic(t, "task retirement", err)
		testassert.Must(t, os.Chmod(tasks, 0o700))
		result, err := s.RetireTaskContext(t.Context(), id, futureCutoff(), &retirementfixture.Guard{})
		testassert.Must(t, err)
		if !result.Retired {
			t.Fatalf("retirement after the mode is restored = %+v", result)
		}
	})
	t.Run("task retirement record", func(t *testing.T) {
		s := retentionStore(t)
		id := releasedSessionTask(t, s).TaskID
		s.SetFaultInjector(&retirementfault.Persistent{RenameErr: errors.New("injected retirement rename fault")})
		if _, err := s.RetireTaskContext(t.Context(), id, futureCutoff(), &retirementfixture.Guard{}); err == nil {
			t.Fatal("the recorded retirement fixture was not interrupted")
		}
		ids := retentionpath.Records(s.Root)
		s.SetFaultInjector(retirementfault.UnsafeDirectory(ids))
		_, err := s.RetireTaskContext(t.Context(), id, futureCutoff(), &retirementfixture.Guard{})
		s.SetFaultInjector(nil)
		requireBarrierDiagnostic(t, "task retirement record", err)
		testassert.Must(t, os.Chmod(ids, 0o700))
		result, err := s.RetireTaskContext(t.Context(), id, futureCutoff(), &retirementfixture.Guard{})
		testassert.Must(t, err)
		if !result.Retired || !result.Resumed {
			t.Fatalf("resumed retirement after the mode is restored = %+v", result)
		}
	})
}

func retirementSessionDirectory(s *Store) string {
	return filepath.Join(s.Root, "sessions", taskdigest.ComputeSHA256([]byte(handoffProvider+":"+retirementConversation)))
}

// The retirement fence refuses creation and launch permanently, so it proves
// the record it refuses on; an assessment reads the same record and proves
// nothing.
func TestRetirementFenceProvesTheRecordItRefusesOn(t *testing.T) {
	s := retentionStore(t)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	publishedRetirementTask(t, td)
	interrupted := &retirementfault.Persistent{RenameErr: errors.New("injected rename failure")}
	s.SetFaultInjector(interrupted)
	_, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
	s.SetFaultInjector(nil)
	if !errors.Is(err, interrupted.RenameErr) {
		t.Fatalf("interrupted retirement = %v", err)
	}

	fault := prooffixture.FailRecords(retentionpath.Records(s.Root))
	s.SetFaultInjector(fault)
	t.Cleanup(func() { s.SetFaultInjector(nil) })
	if _, err = s.AssessTaskRetirementContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{}); !errors.Is(err, taskretirement.ErrTaskPruned) || fault.Proofs() != 0 {
		t.Fatalf("assessment of a recorded retirement = %v with %d proofs; want %v and no proof", err, fault.Proofs(), taskretirement.ErrTaskPruned)
	}
	err = td.RequireTaskLaunchPermissionContext(t.Context())
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskretirement.ErrTaskPruned) {
		t.Fatalf("launch permission over an unproven retirement record = %v, want uncertain durability only", err)
	}
	s.SetFaultInjector(nil)
	if err = td.RequireTaskLaunchPermissionContext(t.Context()); !errors.Is(err, taskretirement.ErrTaskPruned) {
		t.Fatalf("launch permission after the proof succeeds = %v, want %v", err, taskretirement.ErrTaskPruned)
	}
}

// Retirement deletes the proof a released claim rests on, so it proves the
// session directory that keeps the release, as an uncertainty that returns no
// decision and retires nothing.
func TestRetirementProvesAReleasedClaimsSessionDirectory(t *testing.T) {
	s := retentionStore(t)
	td := releasedSessionTask(t, s)

	s.SetFaultInjector(prooffixture.FailRecords(retirementSessionDirectory(s)))
	result, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || result.Retired || result.Decision != (retention.Decision{}) {
		t.Fatalf("retirement over an unproven session directory = %+v, %v; want uncertain durability and no decision", result, err)
	}
	requireNotRetired(t, s, td.TaskID)
	result, err = s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
	if err != nil || !result.Retired {
		t.Fatalf("retirement after the proof succeeds = %+v, %v", result, err)
	}
}

// A resumed retirement reports the task retired only once its record is
// proven; with that proof failing it reports nothing.
func TestResumedRetirementReportsNothingOverAnUnprovenRecord(t *testing.T) {
	s := retentionStore(t)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	publishedRetirementTask(t, td)
	interrupted := &retirementfault.Persistent{RenameErr: errors.New("injected rename failure")}
	s.SetFaultInjector(interrupted)
	_, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
	if !errors.Is(err, interrupted.RenameErr) {
		t.Fatalf("interrupted retirement = %v", err)
	}

	s.SetFaultInjector(&retirementfault.Persistent{Barrier: retentionpath.Records(s.Root), BarrierErr: errors.New("injected record barrier failure")})
	result, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || result.Retired || result.Decision != (retention.Decision{}) {
		t.Fatalf("resume over an unproven record = %+v, %v; want uncertain durability and no decision", result, err)
	}
	if _, statErr := os.Lstat(filepath.Join(s.Root, "tasks", td.TaskID)); statErr != nil {
		t.Fatalf("task directory moved before the record was proven: %v", statErr)
	}
	result, err = s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
	if err != nil || !result.Retired || !result.Resumed {
		t.Fatalf("resume after the proof succeeds = %+v, %v", result, err)
	}
}

// The first apply decides activation on ProveTaskRetirementContext, which
// carries every proof of a retirement and commits nothing: with a proof
// failing it returns no decision, and it works before the feature is active.
func TestRetirementProofBeforeActivationProvesAndCommitsNothing(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := releasedSessionTask(t, s)
	guard := &retirementfixture.Guard{}

	for name, directory := range map[string]string{"task records": td.Dir, "session directory": retirementSessionDirectory(s)} {
		s.SetFaultInjector(prooffixture.FailRecords(directory))
		decision, err := s.ProveTaskRetirementContext(t.Context(), td.TaskID, futureCutoff(), guard)
		s.SetFaultInjector(nil)
		if !errors.Is(err, prooferr.ErrUncertainDurability) || decision != (retention.Decision{}) {
			t.Fatalf("proof over unproven %s = %+v, %v; want uncertain durability and no decision", name, decision, err)
		}
	}
	decision, err := s.ProveTaskRetirementContext(t.Context(), td.TaskID, futureCutoff(), guard)
	if err != nil || !decision.Eligible {
		t.Fatalf("proof of an eligible task = %+v, %v", decision, err)
	}
	requireNotRetired(t, s, td.TaskID)
	if active, activeErr := s.taskRetentionActiveContext(t.Context()); activeErr != nil || active {
		t.Fatalf("retention active after a proof = %t, %v; want inactive", active, activeErr)
	}
}

func budgetReleasedRetirementTask(t *testing.T, s *Store) *TaskDir {
	t.Helper()
	req, meta, brief := taskfixture.Input(t, s.RootID)
	meta.SupervisorConfig.ClientExecutable = "/fake/pueue"
	meta.SupervisorConfig.ClientSHA256 = taskdigest.ComputeSHA256([]byte("client"))
	meta.SupervisorConfig.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("resolved"))
	predecessor, err := randomid.NewTaskID()
	testassert.Must(t, err)
	req.PriorSession = &taskspec.PriorSession{Provider: req.Provider, ConversationID: retirementConversation, PredecessorTaskID: predecessor}
	td, err := s.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, td.Close()) })
	testassert.Must(t, td.ClaimSession(req.Provider, retirementConversation))
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	start := executionfixture.Consume(t, td.PrepareStart)
	t.Cleanup(func() { testassert.Must(t, start.Release()) })
	testassert.Must(t, td.RecordStarted(0))
	testassert.Must(t, td.WriteRawFiles("answer\n", ""))
	recordHandoffBudgetStop(t, td)
	_, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	testassert.Must(t, err)
	testassert.Must(t, start.Release())
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredNative)
	testassert.Must(t, td.ReleaseSessionAfterTimeout(req.Provider, retirementConversation))
	executionfixture.Collect(t, td.Collect)
	return td
}

// A release bound to a terminated budget stop is proven by the stop
// directory, which retirement proves before it commits.
func TestRetirementProvesTheBudgetStopWitnessOfItsRelease(t *testing.T) {
	s := retentionStore(t)
	td := budgetReleasedRetirementTask(t, s)
	s.SetFaultInjector(prooffixture.Fail(nil, []string{filepath.Join(td.Dir, stopDirectory)}))
	_, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("retirement over an unproven release witness = %v", err)
	}
	requireNotRetired(t, s, td.TaskID)
	result, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementfixture.Guard{})
	testassert.Must(t, err)
	if !result.Retired {
		t.Fatalf("retirement after the proof succeeded = %+v", result)
	}
}
