package taskdir

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/retention"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"golang.org/x/sys/unix"
)

const retirementConversation = "retention-chain"

// reclaimTestLimit covers every entry a single-task test creates in one pass.
const (
	reclaimTestLimit  = 32
	reclaimTestBudget = time.Minute
)

// retirementGuard supplies external facts. The zero value reports every
// external fact as positively clear.
type retirementGuard struct {
	facts *retention.ExternalFacts
	calls int
}

func clearExternalFacts() retention.ExternalFacts {
	return retention.ExternalFacts{
		QueueRow:              retention.ObservationAbsent,
		CustodyReleasePending: retention.ObservationAbsent,
		Schedule:              retention.ScheduleNone,
		WorkspaceRegistration: retention.ObservationAbsent,
	}
}

func (g *retirementGuard) TaskRetirementFactsContext(context.Context, string) (retention.ExternalFacts, error) {
	g.calls++
	if g.facts != nil {
		return *g.facts, nil
	}
	return clearExternalFacts(), nil
}

func retentionStore(t *testing.T) *Store {
	t.Helper()
	s := testStore(t)
	must(t, s.EnableTaskRetentionContext(t.Context()))
	return s
}

func futureCutoff() time.Time { return time.Now().Add(time.Hour) }

// publishedRetirementTask is sealed, natively closed and published.
func publishedRetirementTask(t *testing.T, td *TaskDir) {
	t.Helper()
	sealHandoffTask(t, td)
	recordHandoffLifetime(t, td, task.LifetimeClosureRegisteredNative)
	publishHandoffOutcome(t, td)
}

func neverStartedRetirementTask(t *testing.T, td *TaskDir) {
	t.Helper()
	proven, _, err := td.FenceUnlaunchedTaskContext(t.Context())
	must(t, err)
	if !proven {
		t.Fatal("never-started fixture was not fenced")
	}
}

func sessionRetirementTask(t *testing.T, s *Store) *TaskDir {
	t.Helper()
	req, meta, brief := preparedInput(t, s)
	predecessor, err := randomid.NewTaskID()
	must(t, err)
	req.PriorSession = &task.PriorSession{Provider: req.Provider, ConversationID: retirementConversation, PredecessorTaskID: predecessor}
	td, err := s.CreateTask(req.TaskID, req, brief, meta)
	must(t, err)
	t.Cleanup(func() { must(t, td.Close()) })
	must(t, td.ClaimSession(req.Provider, retirementConversation))
	return td
}

func releasedSessionTask(t *testing.T, s *Store) *TaskDir {
	t.Helper()
	td := sessionRetirementTask(t, s)
	sealHandoffTask(t, td)
	recordHandoffLifetime(t, td, task.LifetimeClosureRegisteredNative)
	outcome := publishHandoffOutcome(t, td)
	must(t, td.ReleaseSession(handoffProvider, retirementConversation, outcome.EvidenceSHA256))
	return td
}

func trashPath(s *Store, id string) string { return s.retentionPath(retentionTrashName, id) }

func requireRetired(t *testing.T, s *Store, id string, publication task.TaskRetirementPublication) *task.TaskRetirementRecord {
	t.Helper()
	testAbsent(t, filepath.Join(s.Root, "tasks", id))
	if _, err := os.Lstat(trashPath(s, id)); err != nil {
		t.Fatalf("retired directory is not in trash: %v", err)
	}
	record, err := s.ReadTaskRetirementContext(t.Context(), id)
	must(t, err)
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
	must(t, err)
	if record != nil {
		t.Fatalf("refused task has a retirement record: %+v", record)
	}
}

func TestRetirementRequiresActivatedFeature(t *testing.T) {
	s := testStore(t)
	td := preparedTask(t, s)
	publishedRetirementTask(t, td)
	_, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementGuard{})
	if !errors.Is(err, ErrTaskRetentionInactive) {
		t.Fatalf("retire without feature = %v, want %v", err, ErrTaskRetentionInactive)
	}
	requireNotRetired(t, s, td.TaskID)
	must(t, s.EnableTaskRetentionContext(t.Context()))
	before := readTestFile(t, filepath.Join(s.Root, "root.json"))
	must(t, s.EnableTaskRetentionContext(t.Context()))
	if !bytes.Equal(before, readTestFile(t, filepath.Join(s.Root, "root.json"))) {
		t.Fatal("repeated activation rewrote root.json")
	}
	features, err := s.ConnectorFeaturesContext(t.Context())
	must(t, err)
	if !reflect.DeepEqual(features, []string{task.TaskRetentionFeature}) {
		t.Fatalf("root features = %v", features)
	}
}

func TestRetirementAcceptsEveryProvenClass(t *testing.T) {
	cases := map[string]struct {
		prepare     func(*testing.T, *Store) *TaskDir
		publication task.TaskRetirementPublication
		session     bool
	}{
		"published": {func(t *testing.T, s *Store) *TaskDir {
			td := preparedTask(t, s)
			publishedRetirementTask(t, td)
			return td
		}, task.TaskRetirementCommitted, false},
		"closed unsealed": {func(t *testing.T, s *Store) *TaskDir {
			td := preparedTask(t, s)
			recordHandoffLifetime(t, td, task.LifetimeClosureRegisteredRecovered)
			return td
		}, task.TaskRetirementUnpublished, false},
		"never started": {func(t *testing.T, s *Store) *TaskDir {
			td := supervisorTask(t, s)
			neverStartedRetirementTask(t, td)
			return td
		}, task.TaskRetirementNeverStarted, false},
		"released successor": {releasedSessionTask, task.TaskRetirementCommitted, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := retentionStore(t)
			td := tc.prepare(t, s)
			guard := &retirementGuard{}
			decision, err := s.AssessTaskRetirementContext(t.Context(), td.TaskID, futureCutoff(), guard)
			must(t, err)
			if !decision.Eligible {
				t.Fatalf("assessment = %+v, want eligible", decision)
			}
			result, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), guard)
			must(t, err)
			if !result.Decision.Eligible || !result.Retired || !result.CleanupPending || result.Resumed {
				t.Fatalf("retirement = %+v", result)
			}
			record := requireRetired(t, s, td.TaskID, tc.publication)
			if (record.SessionReleaseSHA256 != "") != tc.session {
				t.Fatalf("session release attestation = %q, want present=%t", record.SessionReleaseSHA256, tc.session)
			}
			reclaimed, err := s.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, reclaimTestBudget)
			must(t, err)
			if !reflect.DeepEqual(reclaimed.Reclaimed, []string{td.TaskID}) || len(reclaimed.Pending) != 0 {
				t.Fatalf("reclaim = %+v", reclaimed)
			}
			testAbsent(t, trashPath(s, td.TaskID))
			again, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), guard)
			must(t, err)
			if !again.Retired || again.CleanupPending || again.Resumed {
				t.Fatalf("idempotent rerun = %+v", again)
			}
		})
	}
}

func TestRetirementRefusesEachTaskStorageExclusion(t *testing.T) {
	queueRow := clearExternalFacts()
	queueRow.QueueRow = retention.ObservationPresent
	cases := map[string]struct {
		prepare func(*testing.T, *Store) *TaskDir
		cutoff  func() time.Time
		guard   *retirementGuard
		want    retention.Reason
	}{
		"open lifetime": {func(t *testing.T, s *Store) *TaskDir {
			td := preparedTask(t, s)
			recordHandoffLifetime(t, td, task.LifetimeClosureOpen)
			return td
		}, futureCutoff, &retirementGuard{}, retention.ReasonClosureUnproven},
		"prepared only": {preparedTask, futureCutoff, &retirementGuard{}, retention.ReasonClosureUnproven},
		"sealed unpublished": {func(t *testing.T, s *Store) *TaskDir {
			td := preparedTask(t, s)
			sealHandoffTask(t, td)
			recordHandoffLifetime(t, td, task.LifetimeClosureRegisteredNative)
			return td
		}, futureCutoff, &retirementGuard{}, retention.ReasonCollectRequired},
		"too recent": {func(t *testing.T, s *Store) *TaskDir {
			td := preparedTask(t, s)
			publishedRetirementTask(t, td)
			return td
		}, func() time.Time { return time.Now().Add(-time.Hour) }, &retirementGuard{}, retention.ReasonTooRecent},
		"unreleased claim": {func(t *testing.T, s *Store) *TaskDir {
			td := sessionRetirementTask(t, s)
			publishedRetirementTask(t, td)
			return td
		}, futureCutoff, &retirementGuard{}, retention.ReasonSessionReleasePending},
		"external queue row": {func(t *testing.T, s *Store) *TaskDir {
			td := preparedTask(t, s)
			publishedRetirementTask(t, td)
			return td
		}, futureCutoff, &retirementGuard{facts: &queueRow}, retention.ReasonQueueRowPresent},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := retentionStore(t)
			td := tc.prepare(t, s)
			decision, err := s.AssessTaskRetirementContext(t.Context(), td.TaskID, tc.cutoff(), tc.guard)
			must(t, err)
			if decision != retention.Refused(tc.want) {
				t.Fatalf("assessment = %+v, want %s", decision, tc.want)
			}
			result, err := s.RetireTaskContext(t.Context(), td.TaskID, tc.cutoff(), tc.guard)
			must(t, err)
			if result.Decision != retention.Refused(tc.want) || result.Retired {
				t.Fatalf("retirement = %+v, want refusal %s", result, tc.want)
			}
			requireNotRetired(t, s, td.TaskID)
		})
	}
}

func TestRetirementRefusesWhileAnotherOwnerHoldsTheTask(t *testing.T) {
	s := retentionStore(t)
	td := preparedTask(t, s)
	publishedRetirementTask(t, td)
	holder, err := s.OpenTask(td.TaskID)
	must(t, err)
	defer func() { must(t, holder.Close()) }()
	must(t, holder.runLock.LockEXNonblocking())
	result, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementGuard{})
	must(t, err)
	if result.Decision != retention.Refused(retention.ReasonOwnerBusy) {
		t.Fatalf("busy retirement = %+v", result)
	}
	must(t, holder.runLock.Unlock())
	requireNotRetired(t, s, td.TaskID)
}

func TestRetirementAssessmentIsPassive(t *testing.T) {
	s := testStore(t)
	published := preparedTask(t, s)
	publishedRetirementTask(t, published)
	sealed := preparedTask(t, s)
	sealHandoffTask(t, sealed)
	recordHandoffLifetime(t, sealed, task.LifetimeClosureRegisteredNative)
	claimant := sessionRetirementTask(t, s)
	publishedRetirementTask(t, claimant)
	before := snapshotTree(t, s.Root)
	for _, td := range []*TaskDir{published, sealed, claimant} {
		if _, err := s.AssessTaskRetirementContext(t.Context(), td.TaskID, futureCutoff(), &retirementGuard{}); err != nil {
			t.Fatal(err)
		}
	}
	if after := snapshotTree(t, s.Root); !reflect.DeepEqual(before, after) {
		t.Fatalf("assessment changed the state root:\nbefore=%v\nafter=%v", before, after)
	}
}

func TestRetirementFencesTheIDForCreationAndLaunch(t *testing.T) {
	s := retentionStore(t)
	req, meta, brief := preparedInput(t, s)
	meta.SupervisorConfig.ClientExecutable = "/fake/pueue"
	meta.SupervisorConfig.ClientSHA256 = task.ComputeSHA256([]byte("client"))
	meta.SupervisorConfig.ResolvedConfigSHA256 = task.ComputeSHA256([]byte("resolved"))
	td, err := s.CreateTask(req.TaskID, req, brief, meta)
	must(t, err)
	defer func() { must(t, td.Close()) }()
	neverStartedRetirementTask(t, td)
	_, err = s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementGuard{})
	must(t, err)
	// The exact same specification would otherwise be accepted idempotently.
	recreated, err := s.CreateTask(req.TaskID, req, brief, meta)
	if !errors.Is(err, task.ErrTaskPruned) {
		if recreated != nil {
			must(t, recreated.Close())
		}
		t.Fatalf("recreating a retired ID = %v, want %v", err, task.ErrTaskPruned)
	}
	testAbsent(t, filepath.Join(s.Root, "tasks", req.TaskID))
	if _, err = s.OpenTask(req.TaskID); !errors.Is(s.ClassifyTaskAbsence(t.Context(), req.TaskID, err), task.ErrTaskPruned) {
		t.Fatalf("retired task absence = %v", err)
	}
}

func TestClassifyTaskAbsenceRequiresAValidRecordAndAbsentDirectory(t *testing.T) {
	s := retentionStore(t)
	unknown := newTaskID(t)
	cause := os.ErrNotExist
	if got := s.ClassifyTaskAbsence(t.Context(), unknown, cause); !errors.Is(got, cause) || errors.Is(got, task.ErrTaskPruned) {
		t.Fatalf("never-created task = %v, want unchanged", got)
	}
	td := preparedTask(t, s)
	publishedRetirementTask(t, td)
	fault := &retirementFault{renameErr: errors.New("injected rename failure")}
	s.SetFaultInjector(fault)
	_, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementGuard{})
	s.SetFaultInjector(nil)
	if !errors.Is(err, fault.renameErr) {
		t.Fatalf("interrupted retirement = %v", err)
	}
	if got := s.ClassifyTaskAbsence(t.Context(), td.TaskID, cause); !errors.Is(got, cause) || errors.Is(got, task.ErrTaskPruned) {
		t.Fatalf("present directory with record = %v, want unchanged", got)
	}
	if err = td.RequireTaskLaunchPermissionContext(t.Context()); !errors.Is(err, task.ErrTaskPruned) {
		t.Fatalf("launch permission with retirement record = %v, want %v", err, task.ErrTaskPruned)
	}
	writeTestFile(t, s.retirementRecordPath(td.TaskID), []byte("{"))
	must(t, os.Rename(filepath.Join(s.Root, "tasks", td.TaskID), filepath.Join(t.TempDir(), "moved")))
	got := s.ClassifyTaskAbsence(t.Context(), td.TaskID, cause)
	if !errors.Is(got, cause) || !errors.Is(got, task.ErrEvidenceFault) || errors.Is(got, task.ErrTaskPruned) || taskDisappearance(got) {
		t.Fatalf("unreadable record = %v, want the absence joined to an evidence fault", got)
	}
}

// retirementFault injects failures at retirement-only steps and at the
// retirement record's link.
type retirementFault struct {
	BaseFaultInjector
	mu         sync.Mutex
	linkErr    error
	renameErr  error
	barrier    string
	barrierErr error
	reclaimErr error
}

func (f *retirementFault) OnLink(_, destination string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.linkErr != nil && filepath.Base(filepath.Dir(destination)) == retentionIDsName {
		return f.linkErr
	}
	return nil
}

func (f *retirementFault) OnRetirementRename(string, string) error { return f.renameErr }
func (f *retirementFault) OnRetirementBarrier(directory string) error {
	if f.barrierErr != nil && directory == f.barrier {
		return f.barrierErr
	}
	return nil
}
func (f *retirementFault) OnRetirementReclaim(string) error { return f.reclaimErr }

func reopenRetentionStore(t *testing.T, s *Store) *Store {
	t.Helper()
	root := s.Root
	must(t, s.Close())
	reopened, err := OpenStore(root)
	must(t, err)
	t.Cleanup(func() { must(t, reopened.Close()) })
	return reopened
}

func TestRetirementFaultsResumeThroughTheProductionStore(t *testing.T) {
	injected := errors.New("injected retirement fault")
	cases := map[string]struct {
		fault       func(*Store) *retirementFault
		recorded    bool
		moved       bool
		wantResumed bool
	}{
		"record link": {func(*Store) *retirementFault { return &retirementFault{linkErr: injected} }, false, false, false},
		"rename":      {func(*Store) *retirementFault { return &retirementFault{renameErr: injected} }, true, false, true},
		"tasks barrier": {func(s *Store) *retirementFault {
			return &retirementFault{barrier: filepath.Join(s.Root, "tasks"), barrierErr: injected}
		}, true, true, false},
		"trash barrier": {func(s *Store) *retirementFault {
			return &retirementFault{barrier: s.retentionPath(retentionTrashName), barrierErr: injected}
		}, true, true, false},
		"session barrier": {func(s *Store) *retirementFault {
			return &retirementFault{barrier: filepath.Join(s.Root, "sessions", task.ComputeSHA256([]byte(handoffProvider+":"+retirementConversation))), barrierErr: injected}
		}, false, false, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := retentionStore(t)
			td := releasedSessionTask(t, s)
			id := td.TaskID
			s.SetFaultInjector(tc.fault(s))
			_, err := s.RetireTaskContext(t.Context(), id, futureCutoff(), &retirementGuard{})
			s.SetFaultInjector(nil)
			if !errors.Is(err, injected) {
				t.Fatalf("faulted retirement = %v", err)
			}
			record, err := s.ReadTaskRetirementContext(t.Context(), id)
			must(t, err)
			if (record != nil) != tc.recorded {
				t.Fatalf("record after fault = %+v, want present=%t", record, tc.recorded)
			}
			_, movedErr := os.Lstat(trashPath(s, id))
			if (movedErr == nil) != tc.moved {
				t.Fatalf("trash after fault = %v, want moved=%t", movedErr, tc.moved)
			}
			reopened := reopenRetentionStore(t, s)
			result, err := reopened.RetireTaskContext(t.Context(), id, futureCutoff(), &retirementGuard{})
			must(t, err)
			if !result.Retired || !result.CleanupPending || result.Resumed != tc.wantResumed {
				t.Fatalf("rerun = %+v, want resumed=%t", result, tc.wantResumed)
			}
			requireRetired(t, reopened, id, task.TaskRetirementCommitted)
			again, err := reopened.RetireTaskContext(t.Context(), id, futureCutoff(), &retirementGuard{})
			must(t, err)
			if !again.Retired || again.Resumed || !again.CleanupPending {
				t.Fatalf("idempotent rerun = %+v", again)
			}
		})
	}
}

func TestRetirementReclaimVisitsEachEntryOnceAcrossBoundedPasses(t *testing.T) {
	s := retentionStore(t)
	var retired []string
	for range 3 {
		td := preparedTask(t, s)
		publishedRetirementTask(t, td)
		_, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementGuard{})
		must(t, err)
		retired = append(retired, td.TaskID)
	}
	unrecorded := preparedTask(t, s)
	publishedRetirementTask(t, unrecorded)
	must(t, os.Rename(filepath.Join(s.Root, "tasks", unrecorded.TaskID), trashPath(s, unrecorded.TaskID)))
	all := append(slices.Clone(retired), unrecorded.TaskID)
	slices.Sort(all)

	if _, err := s.ReclaimRetiredTasksContext(t.Context(), "", 0, reclaimTestBudget); !errors.Is(err, task.ErrInvariantFault) {
		t.Fatalf("zero limit = %v, want %v", err, task.ErrInvariantFault)
	}
	if _, err := s.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, 0); !errors.Is(err, task.ErrInvariantFault) {
		t.Fatalf("zero budget = %v, want %v", err, task.ErrInvariantFault)
	}
	// An elapsed budget still visits one entry, then yields the rest.
	first, err := s.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, time.Nanosecond)
	must(t, err)
	if !first.More || first.Last != all[0] || len(first.Reclaimed)+len(first.Pending) != 1 {
		t.Fatalf("budget-bounded pass = %+v, want only %s", first, all[0])
	}
	visitedFirst := append(slices.Clone(first.Reclaimed), pendingNames(first.Pending)...)
	visited := visitedFirst
	reclaimed := slices.Clone(first.Reclaimed)
	pending := slices.Clone(first.Pending)
	after := first.Last
	for pass := 0; ; pass++ {
		result, err := s.ReclaimRetiredTasksContext(t.Context(), after, 2, reclaimTestBudget)
		must(t, err)
		visited = append(visited, append(slices.Clone(result.Reclaimed), pendingNames(result.Pending)...)...)
		reclaimed = append(reclaimed, result.Reclaimed...)
		pending = append(pending, result.Pending...)
		if want := pass == 0; result.More != want {
			t.Fatalf("pass %d More = %t, want %t", pass, result.More, want)
		}
		if !result.More {
			break
		}
		after = result.Last
	}
	slices.Sort(visited)
	slices.Sort(reclaimed)
	slices.Sort(retired)
	if !reflect.DeepEqual(visited, all) || !reflect.DeepEqual(reclaimed, retired) {
		t.Fatalf("visited %v reclaimed %v, want visited %v reclaimed %v", visited, reclaimed, all, retired)
	}
	if want := []ReclaimPending{{Name: unrecorded.TaskID, Reason: ReclaimPendingRecordMissing}}; !reflect.DeepEqual(pending, want) {
		t.Fatalf("pending = %+v, want %+v", pending, want)
	}
	for _, id := range retired {
		testAbsent(t, trashPath(s, id))
	}
}

func pendingNames(pending []ReclaimPending) []string {
	names := make([]string, 0, len(pending))
	for _, entry := range pending {
		names = append(names, entry.Name)
	}
	return names
}

func TestRetirementReclaimResumesAfterPartialRemoval(t *testing.T) {
	s := retentionStore(t)
	td := preparedTask(t, s)
	publishedRetirementTask(t, td)
	_, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementGuard{})
	must(t, err)
	injected := errors.New("injected reclaim fault")
	s.SetFaultInjector(&retirementFault{reclaimErr: injected})
	_, err = s.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, reclaimTestBudget)
	s.SetFaultInjector(nil)
	if !errors.Is(err, injected) {
		t.Fatalf("faulted reclaim = %v", err)
	}
	// A partial removal leaves the same directory inode behind.
	must(t, os.RemoveAll(filepath.Join(trashPath(s, td.TaskID), "raw")))
	reopened := reopenRetentionStore(t, s)
	result, err := reopened.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, reclaimTestBudget)
	must(t, err)
	if !reflect.DeepEqual(result.Reclaimed, []string{td.TaskID}) {
		t.Fatalf("resumed reclaim = %+v", result)
	}
	testAbsent(t, trashPath(reopened, td.TaskID))
	record, err := reopened.ReadTaskRetirementContext(t.Context(), td.TaskID)
	must(t, err)
	if record == nil {
		t.Fatal("reclamation removed the permanent ID fence")
	}
}

// A same-named directory that is not the recorded inode is never renamed or
// removed, in either the task namespace or trash.
func TestRetirementNeverDeletesARecreatedDirectory(t *testing.T) {
	t.Run("task namespace", func(t *testing.T) {
		s := retentionStore(t)
		td := preparedTask(t, s)
		publishedRetirementTask(t, td)
		s.SetFaultInjector(&retirementFault{renameErr: errors.New("injected rename failure")})
		_, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementGuard{})
		s.SetFaultInjector(nil)
		if err == nil {
			t.Fatal("rename fault was not reported")
		}
		source := filepath.Join(s.Root, "tasks", td.TaskID)
		must(t, os.Rename(source, filepath.Join(t.TempDir(), "original")))
		must(t, os.Mkdir(source, 0o700))
		writeTestFile(t, filepath.Join(source, "marker"), []byte("recreated"))
		_, err = s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementGuard{})
		if !errors.Is(err, ErrTaskRetirementConflict) {
			t.Fatalf("recreated directory retirement = %v", err)
		}
		if string(readTestFile(t, filepath.Join(source, "marker"))) != "recreated" {
			t.Fatal("recreated directory changed")
		}
		testAbsent(t, trashPath(s, td.TaskID))
	})
	t.Run("trash", func(t *testing.T) {
		s := retentionStore(t)
		td := preparedTask(t, s)
		publishedRetirementTask(t, td)
		_, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementGuard{})
		must(t, err)
		trashed := trashPath(s, td.TaskID)
		must(t, os.Rename(trashed, filepath.Join(t.TempDir(), "original")))
		must(t, os.Mkdir(trashed, 0o700))
		result, err := s.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, reclaimTestBudget)
		must(t, err)
		want := []ReclaimPending{{Name: td.TaskID, Reason: ReclaimPendingIdentityMismatch}}
		if len(result.Reclaimed) != 0 || !reflect.DeepEqual(result.Pending, want) {
			t.Fatalf("reclaim of replaced trash = %+v", result)
		}
		if _, err = os.Lstat(trashed); err != nil {
			t.Fatalf("replaced trash entry was removed: %v", err)
		}
	})
	t.Run("trash without record", func(t *testing.T) {
		s := retentionStore(t)
		td := preparedTask(t, s)
		publishedRetirementTask(t, td)
		trashed := trashPath(s, td.TaskID)
		must(t, os.MkdirAll(filepath.Dir(trashed), 0o700))
		must(t, os.Rename(filepath.Join(s.Root, "tasks", td.TaskID), trashed))
		if _, err := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementGuard{}); !errors.Is(err, ErrTaskRetirementConflict) {
			t.Fatalf("trash without record = %v, want %v", err, ErrTaskRetirementConflict)
		}
		result, err := s.ReclaimRetiredTasksContext(t.Context(), "", reclaimTestLimit, reclaimTestBudget)
		must(t, err)
		want := []ReclaimPending{{Name: td.TaskID, Reason: ReclaimPendingRecordMissing}}
		if !reflect.DeepEqual(result.Pending, want) {
			t.Fatalf("reclaim without record = %+v", result)
		}
		if _, err = os.Lstat(trashed); err != nil {
			t.Fatalf("unrecorded trash entry was removed: %v", err)
		}
	})
}

// stopWriterGate pauses an existing-task writer at its first directory
// barrier, before it reaches the task directory component.
type stopWriterGate struct {
	BaseFaultInjector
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
	td := supervisorTask(t, s)
	neverStartedRetirementTask(t, td)
	gate := &stopWriterGate{tasks: filepath.Join(s.Root, "tasks"), reached: make(chan struct{}), release: make(chan struct{})}
	s.SetFaultInjector(gate)
	requestID := newTaskID(t)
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
	result, retireErr := s.RetireTaskContext(t.Context(), td.TaskID, futureCutoff(), &retirementGuard{})
	close(gate.release)
	err := <-writer
	s.SetFaultInjector(nil)
	must(t, retireErr)
	if !result.Retired {
		t.Fatalf("retirement under a paused writer = %+v", result)
	}
	if !errors.Is(err, task.ErrTaskPruned) {
		t.Fatalf("resumed stop writer = %v, want %v", err, task.ErrTaskPruned)
	}
	testAbsent(t, filepath.Join(s.Root, "tasks", td.TaskID))
}

// retiredClaimantStore retires one released claimant while a later
// continuation of the same conversation is also released.
func retiredClaimantStore(t *testing.T) (*Store, *TaskDir) {
	t.Helper()
	s := retentionStore(t)
	retired := releasedSessionTask(t, s)
	releasedSessionTask(t, s)
	_, err := s.RetireTaskContext(t.Context(), retired.TaskID, futureCutoff(), &retirementGuard{})
	must(t, err)
	requireRetired(t, s, retired.TaskID, task.TaskRetirementCommitted)
	return s, retired
}

func TestRetiredClaimantStaysReleasedForItsAttestedRelease(t *testing.T) {
	s, _ := retiredClaimantStore(t)
	successor := sessionRetirementTaskWithoutClaim(t, s)
	must(t, successor.ClaimSession(handoffProvider, retirementConversation))
}

func TestRetiredClaimantWithMismatchedAttestationStaysBusy(t *testing.T) {
	s, retired := retiredClaimantStore(t)
	path := s.retirementRecordPath(retired.TaskID)
	var record task.TaskRetirementRecord
	must(t, task.DecodeStrict(readTestFile(t, path), &record))
	record.SessionReleaseSHA256 = task.ComputeSHA256([]byte("another release"))
	data, err := marshalControlRecord(record)
	must(t, err)
	writeTestFile(t, path, data)
	successor := sessionRetirementTaskWithoutClaim(t, s)
	if err = successor.ClaimSession(handoffProvider, retirementConversation); !errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("claim with mismatched attestation = %v, want %v", err, task.ErrSessionBusy)
	}
}

func sessionRetirementTaskWithoutClaim(t *testing.T, s *Store) *TaskDir {
	t.Helper()
	req, meta, brief := preparedInput(t, s)
	predecessor, err := randomid.NewTaskID()
	must(t, err)
	req.PriorSession = &task.PriorSession{Provider: req.Provider, ConversationID: retirementConversation, PredecessorTaskID: predecessor}
	td, err := s.CreateTask(req.TaskID, req, brief, meta)
	must(t, err)
	t.Cleanup(func() { must(t, td.Close()) })
	return td
}

func requireStoreRefusal(t *testing.T, s *Store, id string, want retention.Reason) {
	t.Helper()
	decision, err := s.AssessTaskRetirementContext(t.Context(), id, futureCutoff(), &retirementGuard{})
	must(t, err)
	if decision != retention.Refused(want) {
		t.Fatalf("assessment = %+v, want %s", decision, want)
	}
	result, err := s.RetireTaskContext(t.Context(), id, futureCutoff(), &retirementGuard{})
	must(t, err)
	if result.Decision != retention.Refused(want) || result.Retired {
		t.Fatalf("retirement = %+v, want refusal %s", result, want)
	}
	requireNotRetired(t, s, id)
}

func closedUnsealedTask(t *testing.T, s *Store, req *task.TaskRecord, meta *task.MetaRecord, brief []byte) *TaskDir {
	t.Helper()
	td, err := s.CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
	must(t, err)
	t.Cleanup(func() { must(t, td.Close()) })
	recordHandoffLifetime(t, td, task.LifetimeClosureRegisteredRecovered)
	return td
}

// Every binding and evidence exclusion is proven through the production store:
// each gatherer must observe its fact, refuse, and leave no retirement record.
func TestRetirementRefusesBindingAndEvidenceExclusions(t *testing.T) {
	t.Run("gateway origin", func(t *testing.T) {
		s := retentionStore(t)
		root := enableConnectorFixture(t, s)
		_, err := s.OriginBarrierContext(t.Context(), "gateway", "recovery", "", "generation", root)
		must(t, err)
		inventory, err := s.OriginInventoryContext(t.Context(), "gateway", "generation", "", 10, root)
		must(t, err)
		_, err = s.OriginReopenContext(t.Context(), "gateway", "recovery", "generation", inventory.CompletenessReceipt, root)
		must(t, err)
		req, meta, brief := preparedInput(t, s)
		project, err := ObserveProjectContext(t.Context(), req.CanonicalCwd)
		must(t, err)
		req.ConnectorContext = &task.ConnectorContext{RootToken: root, Project: project}
		req.Origin = &task.GatewayOrigin{GatewayID: "gateway", AdmissionGeneration: "generation", OperationID: req.TaskID, PrincipalRef: "principal", GatewayRequestSHA256: strings.Repeat("a", 64)}
		td := closedUnsealedTask(t, s, req, meta, brief)
		requireStoreRefusal(t, s, td.TaskID, retention.ReasonGatewayOrigin)
	})
	// Each remote-dependency arm has its own case: a remote binding with an
	// ordinary cwd, and a managed-byte consumer without a remote binding.
	t.Run("remote binding with ordinary cwd", func(t *testing.T) {
		s := retentionStore(t)
		req, meta, brief := preparedInput(t, s)
		req.Remote = &task.RemoteBinding{StorageLayout: 2, OriginRootID: strings.Repeat("a", 32), IntentSHA256: strings.Repeat("b", 64), InputSHA256: strings.Repeat("c", 64)}
		td := closedUnsealedTask(t, s, req, meta, brief)
		requireStoreRefusal(t, s, td.TaskID, retention.ReasonRemoteDependency)
	})
	t.Run("managed-byte consumer without remote binding", func(t *testing.T) {
		s := retentionStore(t)
		owner, _, _ := preparedInput(t, s)
		root, err := remotedata.Open(2, s.Root, s.RootID, owner.TaskID, remotedata.Inputs, true)
		must(t, err)
		must(t, root.Mkdir("workspace", 0o700))
		must(t, root.Close())
		req, meta, brief := preparedInput(t, s)
		req.CanonicalCwd, err = remotedata.InputWorkspace(2, s.Root, s.RootID, owner.TaskID)
		must(t, err)
		if req.Remote != nil {
			t.Fatal("consumer fixture has a remote binding")
		}
		td := closedUnsealedTask(t, s, req, meta, brief)
		requireStoreRefusal(t, s, td.TaskID, retention.ReasonRemoteDependency)
	})
	t.Run("workspace binding", func(t *testing.T) {
		s := retentionStore(t)
		req, meta, brief := preparedInput(t, s)
		req.Workspace = &task.WorkspaceBinding{ID: strings.Repeat("d", 32), Reservation: 1, RequestSHA256: task.ComputeSHA256([]byte("workspace request")), BudgetNanos: req.BudgetNanos}
		td := closedUnsealedTask(t, s, req, meta, brief)
		requireStoreRefusal(t, s, td.TaskID, retention.ReasonWorkspaceBound)
	})
	t.Run("invalid publication", func(t *testing.T) {
		s := retentionStore(t)
		req, meta, brief := preparedInput(t, s)
		td := closedUnsealedTask(t, s, req, meta, brief)
		writeTestFile(t, filepath.Join(td.Dir, "result.txt"), []byte("unselected result"))
		requireStoreRefusal(t, s, td.TaskID, retention.ReasonPublicationInvalid)
	})
	t.Run("release digest mismatch", func(t *testing.T) {
		s := retentionStore(t)
		td := releasedSessionTask(t, s)
		path := filepath.Join(s.Root, "sessions", task.ComputeSHA256([]byte(handoffProvider+":"+retirementConversation)), td.TaskID+".release.json")
		var release task.SessionReleaseRecord
		must(t, task.DecodeStrict(readTestFile(t, path), &release))
		release.PredecessorEvidenceSHA256 = task.ComputeSHA256([]byte("another release"))
		data, err := marshalControlRecord(release)
		must(t, err)
		writeTestFile(t, path, data)
		requireStoreRefusal(t, s, td.TaskID, retention.ReasonSessionReleaseMismatch)
	})
	t.Run("namespace refused", func(t *testing.T) {
		s := retentionStore(t)
		enableConnectorFixture(t, s)
		req, _, brief := preparedInput(t, s)
		directory := filepath.Join(s.Root, "tasks", req.TaskID)
		must(t, s.mkdirTaskDirectoryContext(t.Context(), directory, nil))
		must(t, os.WriteFile(filepath.Join(directory, "brief.md"), brief, 0o600))
		refused, err := s.FencePartialTaskContext(t.Context(), req.TaskID, PartialFenceSelection{OperatorUnattributed: true})
		must(t, err)
		if refused.Resolution != "permanently_refused" {
			t.Fatalf("fixture failed to refuse the namespace: %+v", refused)
		}
		requireStoreRefusal(t, s, req.TaskID, retention.ReasonNamespaceRefused)
	})
}

// Identity binds the recorded inode and the parent observed now. A volume
// whose device number changed after a restart still matches; a replaced
// directory, a non-directory or a directory on another filesystem does not.
func TestRetirementIdentityUsesTheCurrentParentDevice(t *testing.T) {
	const inode = 42
	// Device values are untyped constants: unix.Stat_t.Dev is int32 on darwin
	// and uint64 on linux, so a conversion would not compile on both.
	parent := &unix.Stat_t{Mode: unix.S_IFDIR | 0o700, Dev: 9, Ino: 7}
	for name, tc := range map[string]struct {
		entry, parent *unix.Stat_t
		want          bool
	}{
		"recorded inode under the current parent device": {&unix.Stat_t{Mode: unix.S_IFDIR | 0o700, Dev: 9, Ino: inode}, parent, true},
		"replaced directory":                             {&unix.Stat_t{Mode: unix.S_IFDIR | 0o700, Dev: 9, Ino: inode + 1}, parent, false},
		"other filesystem":                               {&unix.Stat_t{Mode: unix.S_IFDIR | 0o700, Dev: 8, Ino: inode}, parent, false},
		"not a directory":                                {&unix.Stat_t{Mode: unix.S_IFREG | 0o600, Dev: 9, Ino: inode}, parent, false},
	} {
		if got := directoryIdentityMatches(tc.entry, tc.parent, inode); got != tc.want {
			t.Errorf("%s: identity match = %t, want %t", name, got, tc.want)
		}
	}
}
