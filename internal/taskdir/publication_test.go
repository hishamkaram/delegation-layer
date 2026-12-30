package taskdir

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"

	"golang.org/x/sys/unix"
)

func TestOversizedOutcomeDoesNotStagePayload(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := executionfixture.WithAnswer(t, s.RootID, s.CreateTask, "answer")
	_, meta, spec, metaHash, err := td.loadAndValidatePreparedSet()
	testassert.Must(t, err)
	seal, err := td.readSeal(meta.Predicate, spec, metaHash)
	testassert.Must(t, err)
	predicate := predicateref.FixturePredicateRef()
	predicate.Version = strings.Repeat("v", controlrecord.MaxControlRecordSize)
	content := []byte("answer")
	candidate := &taskoutcome.OutcomeRecord{SchemaVersion: task.SchemaVersion, RootID: s.RootID, TaskID: td.TaskID, SpecSHA256: spec, MetaSHA256: metaHash, EvidenceSHA256: seal.ManifestSHA256, Predicate: predicate, Verdict: task.VerdictCommitted, Payload: taskpayload.PayloadDescriptor{Basename: "result.txt", Length: int64(len(content)), SHA256: taskdigest.ComputeSHA256(content)}}
	result, cleanup, err := td.publishCandidate(candidate, bytes.NewReader(content))
	testassert.Must(t, cleanup)
	if result != nil || !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
		t.Fatalf("oversized outcome accepted: result=%t err=%v", result != nil, err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "result.txt"))
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "outcome.json"))
}

func TestCollectWithoutEvidenceDoesNotContendWithRunnerStart(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	runner, err := s.OpenTask(td.TaskID)
	testassert.Must(t, err)
	locked := false
	t.Cleanup(func() {
		if locked {
			testassert.Must(t, runner.runLock.Unlock())
		}
		storefixture.Close(t, runner)
	})
	testassert.Must(t, runner.runLock.LockEXNonblocking())
	locked = true

	out, cleanupErr, err := td.Collect(predicateref.FixturePredicateRef())
	testassert.Must(t, cleanupErr)
	if out != nil || !errors.Is(err, task.ErrNoSeal) {
		t.Fatalf("collection without terminal evidence returned outcome=%+v err=%v", out, err)
	}

	testassert.Must(t, runner.runLock.Unlock())
	locked = false
	start, err := td.PrepareStart(0)
	testassert.Must(t, err)
	testassert.Must(t, start.Release())
}

// Observers read a run lock that is held exclusively as a living runner. A
// collector that finds nothing to publish must not look like one, so it asks
// with a shared lock, as they do.
func TestCollectWithoutASealIsNotMistakenForTheRunner(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	start, err := td.PrepareStart(0)
	testassert.Must(t, err)
	observer, err := s.OpenTask(td.TaskID)
	testassert.Must(t, err)
	t.Cleanup(func() { storefixture.Close(t, observer) })

	_, cleanupErr, err := observer.Collect(predicateref.FixturePredicateRef())
	testassert.Must(t, cleanupErr)
	if !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("collection beside a living runner: %v", err)
	}
	testassert.Must(t, start.Release())

	testassert.Must(t, td.runLock.LockSHNonblocking())
	t.Cleanup(func() { testassert.Must(t, td.runLock.Unlock()) })
	_, cleanupErr, err = observer.Collect(predicateref.FixturePredicateRef())
	testassert.Must(t, cleanupErr)
	if !errors.Is(err, task.ErrNoSeal) {
		t.Fatalf("collection beside another observer: %v", err)
	}
	reader, err := OpenReadOnlyStoreContext(t.Context(), s.Root, s.predicates)
	testassert.Must(t, err)
	released, err := reader.RemoteExecutionReleased(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if !released {
		t.Fatal("another observer was taken for the runner")
	}
}

// lateSeal shows the seal only once the collector locks the task, as a runner
// does that seals and lets go between the collector's look and its lock.
type lateSeal struct {
	faultfixture.BaseFaultInjector
	hidden, seal string
	locks        []int
}

func (*lateSeal) OnLockFileBarrier(string) error      { return nil }
func (*lateSeal) OnLockParentDirBarrier(string) error { return nil }
func (l *lateSeal) OnFlock(path string, operation int) error {
	if filepath.Base(path) != ".run.lock" {
		return nil
	}
	l.locks = append(l.locks, operation&^unix.LOCK_NB)
	if len(l.locks) == 1 {
		return os.Rename(l.hidden, l.seal)
	}
	return nil
}

func TestCollectPublishesALateSealUnderItsOwnLock(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := executionfixture.WithAnswer(t, s.RootID, s.CreateTask, "answer")
	fault := &lateSeal{seal: filepath.Join(td.Dir, "provider.exit"), hidden: filepath.Join(t.TempDir(), "provider.exit")}
	testassert.Must(t, os.Rename(fault.seal, fault.hidden))
	s.SetFaultInjector(fault)
	defer s.SetFaultInjector(nil)
	executionfixture.Collect(t, td.Collect)
	if want := []int{unix.LOCK_SH, unix.LOCK_UN, unix.LOCK_EX, unix.LOCK_UN}; !slices.Equal(fault.locks, want) {
		t.Fatalf("run lock operations %v, want %v", fault.locks, want)
	}
}

func TestPublicationAndWinnerAuthority(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := executionfixture.WithAnswer(t, s.RootID, s.CreateTask, "  exact answer\n\n")
	_, cleanupErr, err := td.PublishCandidateForTest(task.VerdictCommitted, "outcome.json", []byte("poison"), predicateref.FixturePredicateRef())
	testassert.Must(t, cleanupErr)
	if err == nil {
		t.Fatal("accepted unsafe candidate")
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "outcome.json"))
	winner := executionfixture.Collect(t, td.Collect)
	bytesBefore := testfiles.Read(t, filepath.Join(td.Dir, "outcome.json"))
	if string(testfiles.Read(t, filepath.Join(td.Dir, "result.txt"))) != "  exact answer\n\n" {
		t.Fatal("answer changed")
	}
	testassert.Must(t, os.Remove(filepath.Join(td.Dir, "provider.exit")))
	again := executionfixture.Collect(t, td.Collect)
	if !reflect.DeepEqual(winner, again) {
		t.Fatal("winner changed without seal")
	}
	conflict, cleanupErr, err := td.PublishCandidateForTest(task.VerdictRejected, "publish.reject", []byte("wrong"), predicateref.FixturePredicateRef())
	testassert.Must(t, cleanupErr)
	if !errors.Is(err, task.ErrOutcomeConflict) || conflict == nil {
		t.Fatalf("lost winner: %v", err)
	}
	if !bytes.Equal(bytesBefore, testfiles.Read(t, filepath.Join(td.Dir, "outcome.json"))) {
		t.Fatal("winner mutated")
	}
	winner.SpecSHA256 = taskdigest.ComputeSHA256([]byte("foreign"))
	data, err := controlrecord.MarshalCanonical(winner)
	testassert.Must(t, err)
	testfiles.Write(t, filepath.Join(td.Dir, "outcome.json"), data)
	insp, err := td.Inspect()
	if err == nil || insp.Outcome != nil || insp.Publication != task.PublicationUnknown {
		t.Fatalf("foreign outcome terminal %+v %v", insp, err)
	}
	out, cleanupErr, err := td.Collect(predicateref.FixturePredicateRef())
	testassert.Must(t, cleanupErr)
	if err == nil || out != nil {
		t.Fatalf("foreign winner returned %+v %v", out, err)
	}
}

func TestOutcomeSurvivesMalformedOptionalReceipts(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := executionfixture.WithAnswer(t, s.RootID, s.CreateTask, "answer")
	winner := executionfixture.Collect(t, td.Collect)
	for _, name := range []string{"provider.exit", "provider.started.json"} {
		testfiles.Write(t, filepath.Join(td.Dir, name), []byte("broken optional receipt"))
	}
	insp, err := td.Inspect()
	testassert.Must(t, err)
	if insp.Outcome == nil || !taskoutcome.CompareOutcomes(insp.Outcome, winner) {
		t.Fatal("optional receipt overrode winner")
	}
	again := executionfixture.Collect(t, td.Collect)
	if !taskoutcome.CompareOutcomes(again, winner) {
		t.Fatal("collector lost winner")
	}
}

func TestPublicationFailureAndRecovery(t *testing.T) {
	for _, target := range []string{"result.txt", "outcome.json"} {
		t.Run(target, func(t *testing.T) {
			s := storefixture.Open(t, InitStore)
			td := executionfixture.WithAnswer(t, s.RootID, s.CreateTask, "answer")
			hook := stagefixture.Track(target, "post-link")
			s.SetFaultInjector(hook)
			out, cleanup, err := td.Collect(predicateref.FixturePredicateRef())
			testassert.Must(t, cleanup)
			if out != nil || !errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("bad uncertainty %v %+v", err, out)
			}
			before := testfiles.Read(t, filepath.Join(td.Dir, target))
			hook.Recover()
			executionfixture.Collect(t, td.Collect)
			if string(before) != string(testfiles.Read(t, filepath.Join(td.Dir, target))) {
				t.Fatal("recovery changed committed bytes")
			}
			if target == "outcome.json" && !slices.Contains(hook.Events(), "post-link:outcome.json") {
				t.Fatal("winner recovery omitted post-winner barrier")
			}
		})
	}
}

// A collection that finds an existing winner returns it only once it is
// proven; with that proof failing it returns no winner beside the uncertainty.
func TestCollectReturnsNoWinnerOverAnUnprovenOutcome(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	publishedRetirementTask(t, td)

	s.SetFaultInjector(prooffixture.FailWinner("outcome.json"))
	winner, cleanupErr, err := td.Collect(predicateref.FixturePredicateRef())
	s.SetFaultInjector(nil)
	if winner != nil || cleanupErr != nil || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("collection over an unproven winner = %+v, %v, %v; want uncertain durability and no winner", winner, cleanupErr, err)
	}
	winner, cleanupErr, err = td.Collect(predicateref.FixturePredicateRef())
	if winner == nil || errors.Join(cleanupErr, err) != nil {
		t.Fatalf("collection of a proven winner = %+v, %v", winner, errors.Join(cleanupErr, err))
	}
}

func TestCollectRefusalProvesWinnerOnlyForActingReader(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := executionfixture.WithAnswer(t, s.RootID, s.CreateTask, "answer\n")
	outcome := executionfixture.Collect(t, td.Collect)
	path := filepath.Join(td.Dir, outcome.Payload.Basename)
	testassert.Must(t, os.Rename(path, path+".original"))
	testassert.Must(t, os.Symlink(path+".original", path))
	probe := &prooffixture.DirectoryTrace{Fail: syscall.EIO}
	s.SetFaultInjector(probe)
	got, cleanup, err := td.CollectReportContext(t.Context(), outcome.Predicate)
	s.SetFaultInjector(nil)
	if got != nil || cleanup != nil || !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, syscall.ELOOP) || len(probe.Dirs) != 0 {
		t.Fatalf("report = %+v, %v, %v, proofs=%v", got, cleanup, err, probe.Dirs)
	}
	checkStopRefusal(t, td, td.Dir, task.ErrEvidenceFault, func() error {
		got, cleanup, err = td.Collect(outcome.Predicate)
		if got != nil || cleanup != nil {
			t.Errorf("acting collection returned %+v, cleanup=%v", got, cleanup)
		}
		return err
	})
	testassert.Must(t, os.Remove(path))
	testassert.Must(t, os.Rename(path+".original", path))
	if got, cleanup, err = td.Collect(outcome.Predicate); err != nil || cleanup != nil || got == nil || !taskoutcome.CompareOutcomes(outcome, got) {
		t.Fatalf("retry = %+v, %v, %v", got, cleanup, err)
	}
}

func TestPublicationDistinguishesUnreadablePayloadFromMismatch(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read a mode-000 file")
	}
	for _, mode := range []string{"collect", "candidate"} {
		t.Run(mode, func(t *testing.T) {
			fixtureStore := storefixture.Open(t, InitStore)
			td := executionfixture.WithAnswer(t, fixtureStore.RootID, fixtureStore.CreateTask, "answer\n")
			path := filepath.Join(td.Dir, "result.txt")
			testassert.Must(t, os.WriteFile(path, []byte("mismatch\n"), 0o600))
			testassert.Must(t, os.Chmod(path, 0))
			publish := func() (*taskoutcome.OutcomeRecord, error, error) {
				if mode == "collect" {
					return td.Collect(predicateref.FixturePredicateRef())
				}
				return td.PublishCandidateForTest(task.VerdictCommitted, "result.txt", []byte("answer\n"), predicateref.FixturePredicateRef())
			}
			requireUnreadable := func() {
				t.Helper()
				outcome, cleanup, err := publish()
				if outcome != nil || cleanup != nil || !errors.Is(err, os.ErrPermission) || errors.Is(err, task.ErrInvariantFault) {
					t.Errorf("unreadable payload = %+v, %v (cleanup %v)", outcome, err, cleanup)
				}
			}
			requireUnreadable()
			testfiles.RequireAbsent(t, filepath.Join(td.Dir, "outcome.json"))
			testassert.Must(t, os.Chmod(path, 0o600))
			outcome, cleanup, err := publish()
			if outcome != nil || cleanup != nil || !errors.Is(err, task.ErrInvariantFault) {
				t.Fatalf("verified mismatch = %+v, %v (cleanup %v)", outcome, err, cleanup)
			}
			testfiles.RequireAbsent(t, filepath.Join(td.Dir, "outcome.json"))
			testassert.Must(t, os.WriteFile(path, []byte("answer\n"), 0o600))
			outcome, cleanup, err = publish()
			if err != nil || cleanup != nil || outcome == nil || outcome.Verdict != task.VerdictCommitted {
				t.Fatalf("matched payload = %+v, %v (cleanup %v)", outcome, err, cleanup)
			}
			testassert.Must(t, os.Chmod(path, 0))
			requireUnreadable()
		})
	}
}

// Recovered collection proves the visible seal before deriving any payload
// or outcome from it.
func TestCollectProvesTheSealBeforeDerivingPublication(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := executionfixture.WithAnswer(t, s.RootID, s.CreateTask, "sealed answer\n")
	fault := prooffixture.Fail([]string{filepath.Join(td.Dir, "provider.exit")}, nil)
	s.SetFaultInjector(fault)
	for attempt := range 2 {
		outcome, cleanup, err := td.Collect(predicateref.FixturePredicateRef())
		if outcome != nil || cleanup != nil || !errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("attempt %d over an unproven seal = %+v, %v (cleanup %v)", attempt, outcome, err, cleanup)
		}
		for _, name := range []string{"result.txt", "publish.reject", "outcome.json"} {
			testfiles.RequireAbsent(t, filepath.Join(td.Dir, name))
		}
	}
	s.SetFaultInjector(nil)
	if outcome := executionfixture.Collect(t, td.Collect); outcome.Verdict != task.VerdictCommitted {
		t.Fatalf("collection after the proof succeeded = %+v", outcome)
	}
}

// The adversarial fixture path classifies its payload proof like every
// other publication and publishes no outcome over a failed one.
func TestCandidateFixtureClassifiesFailedPayloadProof(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := executionfixture.WithAnswer(t, s.RootID, s.CreateTask, "fixture answer\n")
	s.SetFaultInjector(prooffixture.Fail(nil, []string{td.Dir}))
	outcome, cleanup, err := td.PublishCandidateForTest(task.VerdictCommitted, "result.txt", []byte("fixture answer\n"), predicateref.FixturePredicateRef())
	s.SetFaultInjector(nil)
	if outcome != nil || cleanup != nil || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("fixture candidate over a failed payload proof = %+v, %v (cleanup %v)", outcome, err, cleanup)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "outcome.json"))
}

// A publication that loses to an existing outcome still reports its own stage
// cleanup failure; classifying the winner must not discard it.
func TestOutcomeLoserReportsItsCleanupFailure(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := executionfixture.WithAnswer(t, s.RootID, s.CreateTask, "answer")
	_, meta, spec, metaHash, err := td.loadAndValidatePreparedSet()
	testassert.Must(t, err)
	seal, err := td.readSeal(meta.Predicate, spec, metaHash)
	testassert.Must(t, err)
	content := []byte("answer")
	candidate := &taskoutcome.OutcomeRecord{SchemaVersion: task.SchemaVersion, RootID: s.RootID, TaskID: td.TaskID, SpecSHA256: spec, MetaSHA256: metaHash, EvidenceSHA256: seal.ManifestSHA256, Predicate: predicateref.FixturePredicateRef(), Verdict: task.VerdictCommitted, Payload: taskpayload.PayloadDescriptor{Basename: "result.txt", Length: int64(len(content)), SHA256: taskdigest.ComputeSHA256(content)}}
	first, cleanup, err := td.publishCandidate(candidate, bytes.NewReader(content))
	testassert.Must(t, err)
	testassert.Must(t, cleanup)

	s.SetFaultInjector(stagefixture.Inject(stagefixture.Cleanup))
	t.Cleanup(func() { s.SetFaultInjector(nil) })
	again, cleanup, err := td.publishCandidate(candidate, bytes.NewReader(content))
	if err != nil || again == nil || again.EvidenceSHA256 != first.EvidenceSHA256 {
		t.Fatalf("matching loser = %+v, %v; want the existing winner", again, err)
	}
	if cleanup == nil {
		t.Fatal("losing publication discarded its stage cleanup failure")
	}
}
