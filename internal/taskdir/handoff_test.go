package taskdir

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/sessionclaim"
	stopfacts "github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/cancelpoint"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/handoff"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stopinventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submitfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

func TestSealedSuccessfulTerminationReleasesWithoutOutcome(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	testassert.Must(t, td.ClaimSession("fixture:test", "natural-success"))
	p := executionfixture.Consume(t, td.PrepareStart)
	testassert.Must(t, td.WriteRawFiles("answer", ""))
	seal, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	testassert.Must(t, err)
	testassert.Must(t, p.Release())
	testassert.Must(t, td.ReleaseSession("fixture:test", "natural-success", seal.ManifestSHA256))
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "outcome.json"))
	successor := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	testassert.Must(t, successor.ClaimSession("fixture:test", "natural-success"))
}

const (
	handoffProvider     = "fixture:test"
	handoffConversation = "handoff-session"
	handoffCurrentBoot  = "handoff-current-boot"
)

// recordHandoffLifetime writes one canonical closure kind through the
// production lifetime writers. Open writes the registered worker only.
func recordHandoffLifetime(t *testing.T, td *TaskDir, kind lifetimeclosure.LifetimeClosureKind) {
	t.Helper()
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, owner.Release()) }()
	facts := lifetimefixture.PrepareIntent(t, td, time.Time{})
	if kind == lifetimeclosure.LifetimeClosureUnregisteredRecovered {
		_, err = td.RecordLifetimeWorkerAbsenceContext(t.Context(), lifetimerecord.LifetimeAbsenceUnregisteredDisposed, facts.BootID)
		testassert.Must(t, err)
		return
	}
	_, err = td.RecordLifetimeRegistrationContext(t.Context(), facts)
	testassert.Must(t, err)
	worker, err := td.RecordLifetimeWorkerContext(t.Context(), lifetimefacts.LifetimeWorkerFacts{PID: 4242, ProcessStart: "handoff-start", BootID: facts.BootID})
	testassert.Must(t, err)
	switch kind {
	case lifetimeclosure.LifetimeClosureOpen:
	case lifetimeclosure.LifetimeClosureRegisteredNative:
		workerData, marshalErr := controlrecord.MarshalCanonical(worker)
		testassert.Must(t, marshalErr)
		exitCode := 1
		_, err = td.RecordLifetimeWorkerWaitContext(t.Context(), lifetimefacts.LifetimeWorkerWaitFacts{WorkerSHA256: taskdigest.ComputeSHA256(workerData), ChildPID: worker.PID, Result: lifetimerecord.LifetimeWorkerWaitExitError, ExitCode: &exitCode})
		testassert.Must(t, err)
		_, err = td.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationCompleted)
		testassert.Must(t, err)
	case lifetimeclosure.LifetimeClosureLegacyPreviousBoot:
		_, err = td.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationPreviousBoot)
		testassert.Must(t, err)
	case lifetimeclosure.LifetimeClosureRegisteredRecovered:
		_, err = td.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationPreviousBoot)
		testassert.Must(t, err)
		_, err = td.RecordLifetimeWorkerAbsenceContext(t.Context(), lifetimerecord.LifetimeAbsencePreviousBoot, handoffCurrentBoot)
		testassert.Must(t, err)
	case lifetimeclosure.LifetimeClosureUnregisteredRecovered:
		t.Fatal("unregistered closure has no registration")
	}
}

func recordHandoffPreviousBootAbsence(t *testing.T, td *TaskDir) {
	t.Helper()
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, owner.Release()) }()
	_, err = td.RecordLifetimeWorkerAbsenceContext(t.Context(), lifetimerecord.LifetimeAbsencePreviousBoot, handoffCurrentBoot)
	testassert.Must(t, err)
}

// requireHandoffClosure proves the fixture produced the named canonical kind.
func requireHandoffClosure(t *testing.T, td *TaskDir, want lifetimeclosure.LifetimeClosureKind) lifetimeclosure.LifetimeEvidence {
	t.Helper()
	evidence, err := lifetimeread.LoadEvidence(t.Context(), td)
	testassert.Must(t, err)
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err != nil || closure.Kind != want {
		t.Fatalf("closure = %+v err=%v, want %s", closure, err, want)
	}
	return evidence
}

func handoffTask(t *testing.T, s *Store) *TaskDir {
	t.Helper()
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	testassert.Must(t, td.ClaimSession(handoffProvider, handoffConversation))
	return td
}

func handoffReleasePath(td *TaskDir) string {
	return filepath.Join(td.sessionDirectory(handoffProvider, handoffConversation), td.TaskID+".release.json")
}

func readHandoffRelease(t *testing.T, td *TaskDir) (sessionclaim.SessionReleaseRecord, []byte) {
	t.Helper()
	data := testfiles.Read(t, handoffReleasePath(td))
	var release sessionclaim.SessionReleaseRecord
	testassert.Must(t, controlrecord.DecodeStrict(data, &release))
	return release, data
}

func requireNoHandoffPublication(t *testing.T, td *TaskDir) {
	t.Helper()
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "outcome.json"))
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "provider.exit"))
}

func requireHandoffSuccessor(t *testing.T, s *Store) {
	t.Helper()
	successor := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	testassert.Must(t, successor.ClaimSession(handoffProvider, handoffConversation))
}

func requireHandoffSuccessorRefused(t *testing.T, s *Store) {
	t.Helper()
	successor := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	if err := successor.ClaimSession(handoffProvider, handoffConversation); err == nil {
		t.Fatal("successor claimed a session without a valid predecessor handoff")
	}
}

func canonicalTestDigest[T handoff.Witness](t *testing.T, record T) string {
	t.Helper()
	digest, err := handoff.Digest(record)
	testassert.Must(t, err)
	return digest
}

func TestLifetimeClosureReleaseAcceptsEveryClosedKind(t *testing.T) {
	for _, kind := range []lifetimeclosure.LifetimeClosureKind{lifetimeclosure.LifetimeClosureRegisteredNative, lifetimeclosure.LifetimeClosureRegisteredRecovered, lifetimeclosure.LifetimeClosureLegacyPreviousBoot, lifetimeclosure.LifetimeClosureUnregisteredRecovered} {
		t.Run(string(kind), func(t *testing.T) {
			s := storefixture.Open(t, InitStore)
			td := handoffTask(t, s)
			recordHandoffLifetime(t, td, kind)
			evidence := requireHandoffClosure(t, td, kind)
			testassert.Must(t, td.ReleaseSessionAfterLifetimeClosure(handoffProvider, handoffConversation))

			release, _ := readHandoffRelease(t, td)
			want := ""
			if evidence.Termination != nil {
				want = canonicalTestDigest(t, evidence.Termination)
			} else {
				want = canonicalTestDigest(t, evidence.WorkerWait)
			}
			if release.PredecessorEvidenceSHA256 != want {
				t.Fatalf("release digest = %s, want preferred closure witness %s", release.PredecessorEvidenceSHA256, want)
			}
			requireNoHandoffPublication(t, td)
			requireHandoffSuccessor(t, s)
		})
	}
}

func TestLifetimeClosureReleaseRefusesOpenLifetimeAndHeldRunLease(t *testing.T) {
	t.Run("open", func(t *testing.T) {
		s := storefixture.Open(t, InitStore)
		td := handoffTask(t, s)
		recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureOpen)
		if err := td.ReleaseSessionAfterLifetimeClosure(handoffProvider, handoffConversation); !errors.Is(err, task.ErrSessionBusy) {
			t.Fatalf("open lifetime release = %v, want %v", err, task.ErrSessionBusy)
		}
		testfiles.RequireAbsent(t, handoffReleasePath(td))
		requireHandoffSuccessorRefused(t, s)
	})
	t.Run("held run lease", func(t *testing.T) {
		s := storefixture.Open(t, InitStore)
		td := handoffTask(t, s)
		start := executionfixture.Consume(t, td.PrepareStart)
		defer func() { testassert.Must(t, start.Release()) }()
		recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredRecovered)
		if err := td.ReleaseSessionAfterLifetimeClosure(handoffProvider, handoffConversation); !errors.Is(err, task.ErrSessionBusy) {
			t.Fatalf("held run lease release = %v, want %v", err, task.ErrSessionBusy)
		}
		testfiles.RequireAbsent(t, handoffReleasePath(td))
		requireHandoffSuccessorRefused(t, s)
	})
}

func TestLifetimeClosureReleaseRefusesUnknownProofAndCompetingOwner(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := handoffTask(t, s)
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredRecovered)
	unknown := taskdigest.ComputeSHA256([]byte("not a handoff witness"))
	if err := td.ReleaseSession(handoffProvider, handoffConversation, unknown); err == nil {
		t.Fatal("an unknown digest released the session")
	}
	testfiles.RequireAbsent(t, handoffReleasePath(td))

	testassert.Must(t, td.ReleaseSessionAfterLifetimeClosure(handoffProvider, handoffConversation))
	successor := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	testassert.Must(t, successor.ClaimSession(handoffProvider, handoffConversation))
	competitor := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	if err := competitor.ClaimSession(handoffProvider, handoffConversation); !errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("competing claim = %v, want %v", err, task.ErrSessionBusy)
	}
	recordHandoffLifetime(t, competitor, lifetimeclosure.LifetimeClosureRegisteredRecovered)
	if err := competitor.ReleaseSessionAfterLifetimeClosure(handoffProvider, handoffConversation); err == nil {
		t.Fatal("a task without the claim released the active owner's session")
	}
}

func TestLifetimeClosureReleaseRefusesMalformedRequiredClosure(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := handoffTask(t, s)
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredRecovered)
	testfiles.Write(t, filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.TerminationName), []byte("{"))
	if err := td.ReleaseSessionAfterLifetimeClosure(handoffProvider, handoffConversation); err == nil {
		t.Fatal("malformed closure evidence released the session")
	}
	testfiles.RequireAbsent(t, handoffReleasePath(td))
	requireHandoffSuccessorRefused(t, s)
}

func TestLifetimeClosureReleaseSurvivesLaterBudgetObservation(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := handoffTask(t, s)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	testassert.Must(t, executionfixture.Consume(t, td.PrepareStart).Release())
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredRecovered)
	testassert.Must(t, td.ReleaseSessionAfterLifetimeClosure(handoffProvider, handoffConversation))
	_, before := readHandoffRelease(t, td)

	recordHandoffBudgetStop(t, td)
	testassert.Must(t, td.ReleaseSessionAfterTimeout(handoffProvider, handoffConversation))
	requireHandoffReleaseBytes(t, td, before)
	requireHandoffSuccessor(t, s)
}

func TestLegacyPreviousBootReleaseSurvivesLaterMatchingAbsence(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := handoffTask(t, s)
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureLegacyPreviousBoot)
	testassert.Must(t, td.ReleaseSessionAfterLifetimeClosure(handoffProvider, handoffConversation))
	_, before := readHandoffRelease(t, td)

	recordHandoffPreviousBootAbsence(t, td)
	requireHandoffClosure(t, td, lifetimeclosure.LifetimeClosureRegisteredRecovered)
	testassert.Must(t, td.ReleaseSessionAfterLifetimeClosure(handoffProvider, handoffConversation))
	requireHandoffReleaseBytes(t, td, before)
	requireHandoffSuccessor(t, s)
}

func TestLifetimeClosureReleaseSurvivesLateOutcome(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := handoffTask(t, s)
	executionfixture.Seal(t, td)
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredNative)
	testassert.Must(t, td.ReleaseSessionAfterLifetimeClosure(handoffProvider, handoffConversation))
	_, before := readHandoffRelease(t, td)

	outcome := executionfixture.Collect(t, td.Collect)
	testassert.Must(t, td.ReleaseSession(handoffProvider, handoffConversation, outcome.EvidenceSHA256))
	requireHandoffReleaseBytes(t, td, before)
	requireHandoffSuccessor(t, s)
}

func TestSessionClaimProvesTaskConflict(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := sessionRetirementTaskWithoutClaim(t, store)
	checkStopRefusal(t, td, td.Dir, taskfault.ErrIdentityMismatch, func() error {
		return td.ClaimSession(handoffProvider, "different-conversation")
	})
	testfiles.RequireAbsent(t, td.sessionDirectory(handoffProvider, "different-conversation"))
}

func TestSessionRefusalsProveExistingClaimsAndReleases(t *testing.T) {
	for _, record := range []string{"claim", "release", "conflicting retry"} {
		t.Run(record, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			td := releasedSessionTask(t, store)
			successor := sessionRetirementTaskWithoutClaim(t, store)
			dir := retirementSessionDirectory(store)
			act := func() error { return successor.ClaimSession(handoffProvider, retirementConversation) }
			want := taskfault.ErrIdentityMismatch
			if record == "conflicting retry" {
				want = task.ErrEvidenceFault
				act = func() error {
					return td.ReleaseSession(handoffProvider, retirementConversation, taskdigest.ComputeSHA256([]byte("another digest")))
				}
			} else {
				path := filepath.Join(dir, td.TaskID+"."+record+".json")
				before := testfiles.Read(t, path)
				foreign := bytes.ReplaceAll(before, []byte(td.TaskID), []byte(successor.TaskID))
				testassert.Must(t, os.WriteFile(path, foreign, 0o600))
			}
			// Session entry syncs once before the lock. Fail only after the
			// records have been read, while the lock is held.
			store.SetFaultInjector(prooffixture.FailAfter(dir, 1))
			err := act()
			store.SetFaultInjector(nil)
			if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, want) {
				t.Errorf("unproven %s refusal = %v", record, err)
			}
			if err = act(); !errors.Is(err, want) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Errorf("proven %s refusal = %v", record, err)
			}
			testfiles.RequireAbsent(t, filepath.Join(dir, successor.TaskID+".claim.json"))
		})
	}
}

// A native read failure is not a mismatched release. No successor may
// claim on that failure, and retry must still see the original evidence.
func TestSessionClaimKeepsUnavailableHandoff(t *testing.T) {
	for _, family := range []string{"budget", "lifetime", "registration"} {
		t.Run(family, func(t *testing.T) {
			s := storefixture.Open(t, InitStore)
			td := handoffTask(t, s)
			var path string
			if family == "budget" {
				submitfixture.Submit[*SubmissionPermit](t, td)
				submitfixture.Receipt(t, td)
				testassert.Must(t, executionfixture.Consume(t, td.PrepareStart).Release())
				recordHandoffBudgetStop(t, td)
				testassert.Must(t, td.ReleaseSessionAfterTimeout(handoffProvider, handoffConversation))
				path = filepath.Join(td.Dir, stopDirectory, "budget"+stopinventory.ObservedSuffix)
			} else {
				recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredRecovered)
				testassert.Must(t, td.ReleaseSessionAfterLifetimeClosure(handoffProvider, handoffConversation))
				path = filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.TerminationName)
				if family == "registration" {
					path = filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.RegistrationName)
				}
			}
			_, before := readHandoffRelease(t, td)
			successor := taskfixture.Prepared(t, s.RootID, s.CreateTask)
			testassert.Must(t, os.Chmod(path, 0))
			err := successor.ClaimSession(handoffProvider, handoffConversation)
			testassert.Must(t, os.Chmod(path, 0o600))
			if !errors.Is(err, os.ErrPermission) || !recordfault.IOFailed(err) || errors.Is(err, task.ErrSessionBusy) ||
				errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, taskfault.ErrIdentityMismatch) {
				t.Errorf("unavailable %s release = %v", family, err)
			}
			testfiles.RequireAbsent(t, filepath.Join(td.sessionDirectory(handoffProvider, handoffConversation), successor.TaskID+".claim.json"))
			testassert.Must(t, successor.ClaimSession(handoffProvider, handoffConversation))
			requireHandoffReleaseBytes(t, td, before)
		})
	}
}

func TestUnreadableLifetimeDoesNotRevokeMatchingSeal(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := handoffTask(t, store)
	executionfixture.Seal(t, td)
	var seal exitrecord.ProviderExitRecord
	testassert.Must(t, controlrecord.DecodeStrict(testfiles.Read(t, filepath.Join(td.Dir, "provider.exit")), &seal))
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredNative)
	path := filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.TerminationName)
	testassert.Must(t, os.Chmod(path, 0))
	t.Cleanup(func() { testassert.Must(t, os.Chmod(path, 0o600)) })
	testassert.Must(t, td.ReleaseSession(handoffProvider, handoffConversation, seal.ManifestSHA256))
	requireHandoffSuccessor(t, store)
}

// Optional lifetime evidence is not part of an outcome or budget proof, so its
// corruption cannot revoke an earlier release proven by either.
func TestMalformedLifetimeCannotRevokeOutcomeOrBudgetRelease(t *testing.T) {
	t.Run("outcome", func(t *testing.T) {
		s := storefixture.Open(t, InitStore)
		td := handoffTask(t, s)
		executionfixture.Seal(t, td)
		outcome := executionfixture.Collect(t, td.Collect)
		testassert.Must(t, td.ReleaseSession(handoffProvider, handoffConversation, outcome.EvidenceSHA256))
		corruptHandoffLifetime(t, td)
		requireHandoffSuccessor(t, s)
	})
	t.Run("budget", func(t *testing.T) {
		s := storefixture.Open(t, InitStore)
		td := handoffTask(t, s)
		submitfixture.Submit[*SubmissionPermit](t, td)
		submitfixture.Receipt(t, td)
		testassert.Must(t, executionfixture.Consume(t, td.PrepareStart).Release())
		recordHandoffBudgetStop(t, td)
		testassert.Must(t, td.ReleaseSessionAfterTimeout(handoffProvider, handoffConversation))
		corruptHandoffLifetime(t, td)
		requireHandoffSuccessor(t, s)
	})
}

func TestCorruptClosureRevokesOnlyAClosureRelease(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := handoffTask(t, s)
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredRecovered)
	testassert.Must(t, td.ReleaseSessionAfterLifetimeClosure(handoffProvider, handoffConversation))
	corruptHandoffLifetime(t, td)
	requireHandoffSuccessorRefused(t, s)
}

func corruptHandoffLifetime(t *testing.T, td *TaskDir) {
	t.Helper()
	path := filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.TerminationName)
	testassert.Must(t, os.MkdirAll(filepath.Dir(path), 0o700))
	testassert.Must(t, os.WriteFile(path, []byte("{"), 0o600))
}

func recordHandoffBudgetStop(t *testing.T, td *TaskDir) {
	t.Helper()
	permit, err := td.PrepareStop("budget", "budget", time.Now().Add(time.Minute))
	testassert.Must(t, err)
	testassert.Must(t, permit.Consume())
	testassert.Must(t, permit.Release())
	testassert.Must(t, td.RecordStopReplyContext(t.Context(), "budget", stopfacts.StopReplyFacts{NumericTaskID: 7, Action: "kill", Acknowledged: true}))
	testassert.Must(t, td.RecordStopObservationContext(t.Context(), "budget", stopfacts.StopObservationFacts{NumericTaskID: 7, State: "ended", Terminated: true}))
}

func requireHandoffReleaseBytes(t *testing.T, td *TaskDir, want []byte) {
	t.Helper()
	if got := testfiles.Read(t, handoffReleasePath(td)); !bytes.Equal(got, want) {
		t.Fatalf("release bytes changed:\n got %s\nwant %s", got, want)
	}
}

func TestOperatorDispositionDoesNotReleaseSessionOrPermitContinuation(t *testing.T) {
	s, td, queue := operatorDispositionFixture(t)
	testassert.Must(t, td.ClaimSession(handoffProvider, handoffConversation))
	_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	testassert.Must(t, err)
	_, err = td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	testassert.Must(t, err)
	if err = td.ReleaseSessionAfterLifetimeClosure(handoffProvider, handoffConversation); !errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("maintenance permission released session: %v", err)
	}
	testfiles.RequireAbsent(t, handoffReleasePath(td))
	requireHandoffSuccessorRefused(t, s)
}

// Regression: an observation that ended while reading a valid published
// outcome was reported as an invariant fault on the task.
func TestInspectPublishedOutcomeKeepsInterruption(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := handoffTask(t, s)
	executionfixture.Seal(t, td)
	executionfixture.Collect(t, td.Collect)
	ctx := cancelpoint.At(t.Context(), cancelpoint.Site{Caller: ".(*TaskDir).readWinnerRecordContext"})
	_, err := td.InspectContext(ctx)
	if !ctx.Fired() {
		t.Fatal("observation never reached the published outcome read")
	}
	if !prooferr.ContextInterruptionOnly(err) {
		t.Fatalf("ended outcome read = %v, want pure interruption", err)
	}
}

// A closure witness authorizes a session release only once durable: records
// an earlier publisher left visible before their directory barrier are
// acknowledged first, and a failed acknowledgement commits no release.
func TestLifetimeClosureReleaseAcknowledgesItsWitness(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := handoffTask(t, s)
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredNative)
	requireHandoffClosure(t, td, lifetimeclosure.LifetimeClosureRegisteredNative)

	s.SetFaultInjector(prooffixture.FailDirectory(filepath.Join(td.Dir, lifetimepath.Directory)))
	err := td.ReleaseSessionAfterLifetimeClosure(handoffProvider, handoffConversation)
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("release over an unacknowledged closure = %v, want uncertain durability", err)
	}
	testfiles.RequireAbsent(t, handoffReleasePath(td))
	requireHandoffSuccessorRefused(t, s)

	testassert.Must(t, td.ReleaseSessionAfterLifetimeClosure(handoffProvider, handoffConversation))
	requireHandoffSuccessor(t, s)
}

// A terminated budget-stop witness is acknowledged durable before it
// authorizes a session release, like a closure witness.
func TestBudgetStopReleaseAcknowledgesItsWitness(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := handoffTask(t, s)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	testassert.Must(t, executionfixture.Consume(t, td.PrepareStart).Release())
	recordHandoffBudgetStop(t, td)

	s.SetFaultInjector(prooffixture.FailDirectory(filepath.Join(td.Dir, "stop")))
	err := td.ReleaseSessionAfterTimeout(handoffProvider, handoffConversation)
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("release over an unacknowledged budget stop = %v, want uncertain durability", err)
	}
	testfiles.RequireAbsent(t, handoffReleasePath(td))
	requireHandoffSuccessorRefused(t, s)

	testassert.Must(t, td.ReleaseSessionAfterTimeout(handoffProvider, handoffConversation))
	requireHandoffSuccessor(t, s)
}

func TestTimeoutSessionReleaseAllowsExactContinuationBeforeOutcome(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	start := executionfixture.Consume(t, td.PrepareStart)
	stopID := "budget"
	permit, err := td.PrepareStop(stopID, "budget", time.Now().Add(time.Minute))
	testassert.Must(t, err)
	testassert.Must(t, permit.Consume())
	testassert.Must(t, permit.Release())
	testassert.Must(t, td.RecordStopReplyContext(t.Context(), stopID, stopfacts.StopReplyFacts{NumericTaskID: 7, Action: "kill", Acknowledged: true}))
	testassert.Must(t, td.RecordStopObservationContext(t.Context(), stopID, stopfacts.StopObservationFacts{NumericTaskID: 7, State: "ended", Terminated: true}))
	testassert.Must(t, start.Release())
	testfiles.Write(t, filepath.Join(td.Dir, "provider.exit"), []byte("sealed before outcome publication"))
	testassert.Must(t, td.ClaimSession("fixture:test", "timeout-session"))
	testassert.Must(t, td.ReleaseSessionAfterTimeout("fixture:test", "timeout-session"))

	successor := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	testassert.Must(t, successor.ClaimSession("fixture:test", "timeout-session"))
}

func TestTimeoutSessionReleaseRemainsValidAfterOutcomePublication(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	submitfixture.Receipt(t, td)
	start := executionfixture.Consume(t, td.PrepareStart)
	testassert.Must(t, td.RecordStarted(0))
	testassert.Must(t, td.WriteRawFiles("answer\n", ""))
	testassert.Must(t, func() error {
		_, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
		return err
	}())
	stopID := "budget"
	permit, err := td.PrepareStop(stopID, "budget", time.Now().Add(time.Minute))
	testassert.Must(t, err)
	testassert.Must(t, permit.Consume())
	testassert.Must(t, permit.Release())
	testassert.Must(t, td.RecordStopReplyContext(t.Context(), stopID, stopfacts.StopReplyFacts{NumericTaskID: 7, Action: "kill", Acknowledged: true}))
	testassert.Must(t, td.RecordStopObservationContext(t.Context(), stopID, stopfacts.StopObservationFacts{NumericTaskID: 7, State: "ended", Terminated: true}))
	testassert.Must(t, start.Release())
	testassert.Must(t, td.ClaimSession("fixture:test", "timeout-session"))
	testassert.Must(t, td.ReleaseSessionAfterTimeout("fixture:test", "timeout-session"))
	outcome, cleanupErr, collectErr := td.Collect(predicateref.FixturePredicateRef())
	if cleanupErr != nil || collectErr != nil {
		t.Fatalf("publishing delayed outcome cleanup=%v collect=%v", cleanupErr, collectErr)
	}
	if outcome == nil {
		t.Fatal("delayed outcome was not published")
	}
	testassert.Must(t, td.ReleaseSession("fixture:test", "timeout-session", outcome.EvidenceSHA256))

	successor := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	testassert.Must(t, successor.ClaimSession("fixture:test", "timeout-session"))
}
