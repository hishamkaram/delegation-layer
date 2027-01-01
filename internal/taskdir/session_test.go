package taskdir

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/sessionclaim"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retentionpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/retirementfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"

	"golang.org/x/sys/unix"
)

func TestOversizedSessionClaimNeverCommits(t *testing.T) {
	for name, conversation := range controlfixture.OversizedInputs() {
		t.Run(name, func(t *testing.T) {
			s := storefixture.Open(t, InitStore)
			td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
			err := td.ClaimSession("fixture:test", conversation)
			if !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
				t.Fatalf("oversized claim accepted: %v", err)
			}
			testfiles.RequireAbsent(t, filepath.Join(td.sessionDirectory("fixture:test", conversation), td.TaskID+".claim.json"))
		})
	}
}

func TestOversizedSessionReleaseNeverCommits(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	empty := sessionclaim.SessionClaimRecord{SchemaVersion: task.SchemaVersion, RootID: s.RootID, TaskID: td.TaskID, Provider: "fixture:test", ConversationID: "", ClaimedAt: persisttime.Timestamp()}
	data, err := controlrecord.MarshalCanonical(empty)
	testassert.Must(t, err)
	conversation := strings.Repeat("c", controlrecord.MaxControlRecordSize-len(data)-32)
	testassert.Must(t, td.ClaimSession("fixture:test", conversation))
	claimPath := filepath.Join(td.sessionDirectory("fixture:test", conversation), td.TaskID+".claim.json")
	original := testfiles.Read(t, claimPath)
	before, err := os.Stat(claimPath)
	testassert.Must(t, err)
	p := executionfixture.Consume(t, td.PrepareStart)
	testassert.Must(t, td.WriteRawFiles("answer", ""))
	seal, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	testassert.Must(t, err)
	testassert.Must(t, p.Release())
	err = td.ReleaseSession("fixture:test", conversation, seal.ManifestSHA256)
	if !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
		t.Fatalf("oversized release accepted: %v", err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.sessionDirectory("fixture:test", conversation), td.TaskID+".release.json"))
	after, err := os.Stat(claimPath)
	testassert.Must(t, err)
	if !os.SameFile(before, after) || !bytes.Equal(original, testfiles.Read(t, claimPath)) {
		t.Fatal("rejected release changed claim")
	}
}

func historicalClaim(td *TaskDir, conversation string) sessionclaim.SessionClaimRecord {
	return sessionclaim.SessionClaimRecord{SchemaVersion: task.SchemaVersion, RootID: td.store.RootID, TaskID: td.TaskID, Provider: "fixture:test", ConversationID: conversation, ClaimedAt: "2000-01-01T00:00:00Z"}
}

func stageHistoricalSessionRecord(t *testing.T, td *TaskDir, conversation, name string, record any) string {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(record)
	testassert.Must(t, err)
	if len(data) > controlrecord.MaxControlRecordSize {
		t.Fatal("historical fixture exceeded limit")
	}
	testassert.Must(t, td.withSession("fixture:test", conversation, func(dir string) error {
		_, cleanup, writeErr := td.store.stageAndCommit(dir, name, data, nil)
		return errors.Join(writeErr, cleanup)
	}))
	return filepath.Join(td.sessionDirectory("fixture:test", conversation), name)
}

func TestSessionSizeCheckPreservesExistingClaim(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	claim := historicalClaim(td, "")
	base, err := controlrecord.MarshalCanonical(claim)
	testassert.Must(t, err)
	claim.ConversationID = strings.Repeat("c", controlrecord.MaxControlRecordSize-len(base))
	path := stageHistoricalSessionRecord(t, td, claim.ConversationID, td.TaskID+".claim.json", claim)
	original := testfiles.Read(t, path)
	before, err := os.Stat(path)
	testassert.Must(t, err)
	testassert.Must(t, td.ClaimSession("fixture:test", claim.ConversationID))
	after, err := os.Stat(path)
	testassert.Must(t, err)
	if !os.SameFile(before, after) || !bytes.Equal(original, testfiles.Read(t, path)) {
		t.Fatal("claim retry replaced boundary record")
	}
}

func TestSessionSizeCheckPreservesExistingRelease(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := executionfixture.WithAnswer(t, s.RootID, s.CreateTask, "answer")
	_, meta, spec, metaHash, err := td.loadAndValidatePreparedSet()
	testassert.Must(t, err)
	seal, err := td.readSeal(meta.Predicate, spec, metaHash)
	testassert.Must(t, err)
	release := sessionclaim.SessionReleaseRecord{SchemaVersion: task.SchemaVersion, RootID: s.RootID, TaskID: td.TaskID, Provider: "fixture:test", PredecessorEvidenceSHA256: seal.ManifestSHA256, ReleasedAt: "2000-01-01T00:00:00Z"}
	base, err := controlrecord.MarshalCanonical(release)
	testassert.Must(t, err)
	release.ConversationID = strings.Repeat("c", controlrecord.MaxControlRecordSize-len(base))
	stageHistoricalSessionRecord(t, td, release.ConversationID, td.TaskID+".claim.json", historicalClaim(td, release.ConversationID))
	path := stageHistoricalSessionRecord(t, td, release.ConversationID, td.TaskID+".release.json", release)
	original := testfiles.Read(t, path)
	before, err := os.Stat(path)
	testassert.Must(t, err)
	testassert.Must(t, td.ReleaseSession("fixture:test", release.ConversationID, seal.ManifestSHA256))
	after, err := os.Stat(path)
	testassert.Must(t, err)
	if !os.SameFile(before, after) || !bytes.Equal(original, testfiles.Read(t, path)) {
		t.Fatal("release retry replaced boundary record")
	}
}

func TestSessionEvidenceAndReleaseRetry(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	a := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	b := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	provider := "fixture:test"
	conversation := "conversation"
	testassert.Must(t, a.ClaimSession(provider, conversation))
	if err := b.ClaimSession(provider, conversation); !errors.Is(err, task.ErrSessionBusy) {
		t.Fatal(err)
	}
	releasePath := filepath.Join(a.sessionDirectory(provider, conversation), a.TaskID+".release.json")
	testfiles.Write(t, releasePath, []byte("{}"))
	if err := b.ClaimSession(provider, conversation); err == nil {
		t.Fatal("malformed release freed owner")
	}
	testassert.Must(t, os.Remove(releasePath))
	fakeDigest := taskdigest.ComputeSHA256([]byte("fake"))
	testfiles.Write(t, filepath.Join(a.Dir, "provider.exit"), []byte(`{"manifest_sha256":"`+fakeDigest+`","invocation_state":"start_failed"}`))
	if err := a.ReleaseSession(provider, conversation, fakeDigest); err == nil {
		t.Fatal("malformed seal released owner")
	}
	testassert.Must(t, os.Remove(filepath.Join(a.Dir, "provider.exit")))
	p := executionfixture.Consume(t, a.PrepareStart)
	testassert.Must(t, a.WriteRawFiles("answer", ""))
	_, err := a.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	testassert.Must(t, err)
	testassert.Must(t, p.Release())
	winner := executionfixture.Collect(t, a.Collect)
	testassert.Must(t, a.ReleaseSession(provider, conversation, winner.EvidenceSHA256))
	testassert.Must(t, b.ClaimSession(provider, conversation))
	testassert.Must(t, a.ReleaseSession(provider, conversation, winner.EvidenceSHA256))
	if err = a.ClaimSession(provider, conversation); !errors.Is(err, task.ErrSessionBusy) {
		t.Fatal(err)
	}
}

func TestSessionProofRepairsUncertainBarrier(t *testing.T) {
	for _, record := range []string{"provider.exit", "outcome.json"} {
		t.Run(record, func(t *testing.T) { testUncertainSessionProof(t, record) })
	}
}

func testUncertainSessionProof(t *testing.T, record string) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	testassert.Must(t, td.ClaimSession("fixture:test", "uncertain-proof"))
	hook := createUncertainSessionProof(t, td, record)
	_, meta, spec, metaHash, err := td.loadAndValidatePreparedSet()
	testassert.Must(t, err)
	seal, err := td.readSeal(meta.Predicate, spec, metaHash)
	testassert.Must(t, err)
	before := testfiles.Read(t, filepath.Join(td.Dir, record))
	infoBefore, err := os.Stat(filepath.Join(td.Dir, record))
	testassert.Must(t, err)
	if err = td.ReleaseSession("fixture:test", "uncertain-proof", seal.ManifestSHA256); !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("uncertain proof acknowledged: %v", err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.sessionDirectory("fixture:test", "uncertain-proof"), td.TaskID+".release.json"))
	hook.Recover()
	testassert.Must(t, td.ReleaseSession("fixture:test", "uncertain-proof", seal.ManifestSHA256))
	if !slices.Contains(hook.Events(), "post-link:"+record) || slices.Contains(hook.Events(), "link:"+record) {
		t.Fatalf("proof lacked existing-record barrier: %v", hook.Events())
	}
	infoAfter, err := os.Stat(filepath.Join(td.Dir, record))
	testassert.Must(t, err)
	if !os.SameFile(infoBefore, infoAfter) || string(before) != string(testfiles.Read(t, filepath.Join(td.Dir, record))) {
		t.Fatal("proof rewritten")
	}
}

func createUncertainSessionProof(t *testing.T, td *TaskDir, record string) *stagefixture.Ordered {
	t.Helper()
	p := executionfixture.Consume(t, td.PrepareStart)
	testassert.Must(t, td.WriteRawFiles("answer", ""))
	hook := stagefixture.Track(record, "post-link")
	if record == "provider.exit" {
		td.store.SetFaultInjector(hook)
	}
	seal, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	if record == "provider.exit" {
		if seal != nil || !errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatal(err)
		}
	} else {
		testassert.Must(t, err)
	}
	testassert.Must(t, p.Release())
	if record == "outcome.json" {
		td.store.SetFaultInjector(hook)
		out, cleanup, collectErr := td.Collect(predicateref.FixturePredicateRef())
		testassert.Must(t, cleanup)
		if out != nil || !errors.Is(collectErr, prooferr.ErrUncertainDurability) {
			t.Fatal(collectErr)
		}
	}
	return hook
}

func TestContinuationClaimMatchesSavedConversation(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	req, meta, brief := taskfixture.Input(t, s.RootID)
	predecessor, err := randomid.NewTaskID()
	testassert.Must(t, err)
	req.PriorSession = &taskspec.PriorSession{Provider: req.Provider, ConversationID: "saved-conversation", PredecessorTaskID: predecessor}
	td, err := s.CreateTask(req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	defer storefixture.Close(t, td)
	if err = td.ClaimSession(req.Provider, "wrong-conversation"); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("wrong conversation claim accepted: %v", err)
	}
	testfiles.RequireAbsent(t, td.sessionDirectory(req.Provider, "wrong-conversation"))
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "submit.json"))
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "provider.start"))
	testassert.Must(t, td.ClaimSession(req.Provider, "saved-conversation"))
	claim, err := td.readClaim(td.sessionDirectory(req.Provider, "saved-conversation"), td.TaskID, req.Provider, "saved-conversation")
	testassert.Must(t, err)
	if claim.ConversationID != req.PriorSession.ConversationID {
		t.Fatal("claim lost saved binding")
	}
}

func claimedTerminalSession(t *testing.T) (*Store, *TaskDir, string) {
	t.Helper()
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	testassert.Must(t, td.ClaimSession("fixture:test", "release-contention"))
	permit := executionfixture.Consume(t, td.PrepareStart)
	testassert.Must(t, td.WriteRawFiles("answer", ""))
	_, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())
	return s, td, executionfixture.Collect(t, td.Collect).EvidenceSHA256
}

func TestSessionReleaseSeparatesMetadataContentionFromActiveOwnership(t *testing.T) {
	s, td, digest := claimedTerminalSession(t)
	const provider, conversation = "fixture:test", "release-contention"
	fault := &lockFault{path: ".session.lock", failures: []error{unix.EWOULDBLOCK}}
	s.SetFaultInjector(fault)
	err := td.ReleaseSession(provider, conversation, digest)
	s.SetFaultInjector(nil)
	testassert.Must(t, err)
	if fault.calls < 2 {
		t.Fatal("transient lock contention was not exercised")
	}
	path := filepath.Join(td.sessionDirectory(provider, conversation), td.TaskID+".release.json")
	original := testfiles.Read(t, path)
	testassert.Must(t, td.ReleaseSession(provider, conversation, digest))
	if string(original) != string(testfiles.Read(t, path)) {
		t.Fatal("duplicate release rewrote durable evidence")
	}
	successor := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	testassert.Must(t, successor.ClaimSession(provider, conversation))
	if err = td.ClaimSession(provider, conversation); !errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("active successor lost exclusivity: %v", err)
	}
}

func TestSessionReleasePreservesLockIOFailure(t *testing.T) {
	s, td, digest := claimedTerminalSession(t)
	const provider, conversation = "fixture:test", "release-contention"
	s.SetFaultInjector(&lockFault{path: ".session.lock", failures: []error{unix.EIO}})
	err := td.ReleaseSession(provider, conversation, digest)
	s.SetFaultInjector(nil)
	if !errors.Is(err, unix.EIO) {
		t.Fatalf("lock fault hidden: %v", err)
	}
	successor := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	if err = successor.ClaimSession(provider, conversation); !errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("failed release freed the session: %v", err)
	}
}

type sessionReleaseUnlockFault struct {
	lockFault
	unlockFailed bool
}

func (f *sessionReleaseUnlockFault) OnFlock(path string, operation int) error {
	if filepath.Base(path) == ".maintenance.lock" && operation == unix.LOCK_UN && !f.unlockFailed {
		f.unlockFailed = true
		return unix.EIO
	}
	return f.lockFault.OnFlock(path, operation)
}

func TestSessionReleaseRetainsJoinedRunContentionAndUnlockFailure(t *testing.T) {
	s, td, digest := claimedTerminalSession(t)
	fault := &sessionReleaseUnlockFault{lockFault: lockFault{path: ".run.lock", failures: []error{unix.EWOULDBLOCK}}}
	s.SetFaultInjector(fault)
	err := td.ReleaseSession("fixture:test", "release-contention", digest)
	s.SetFaultInjector(nil)
	// Failed unlock conservatively retains the Store's known lease. Its owner
	// explicitly settles it after restoring the native syscall boundary.
	testassert.Must(t, s.maintLock.Unlock())
	if !errors.Is(err, task.ErrSessionBusy) || !errors.Is(err, task.ErrLockBusy) || !errors.Is(err, unix.EIO) || !fault.unlockFailed {
		t.Fatalf("release lost acquisition or cleanup cause: %v", err)
	}
	if prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, task.ErrLockBusy) }) {
		t.Fatalf("unlock failure became pure acquisition contention: %v", err)
	}
	if prooferr.AllErrorCauses(errors.Join(&sessionProofLockError{cause: task.ErrLockBusy}, task.ErrSessionBusy), func(cause error) bool {
		return errors.Is(cause, task.ErrLockBusy)
	}) {
		t.Fatal("independent active ownership became acquisition contention")
	}
	testassert.Must(t, td.ReleaseSession("fixture:test", "release-contention", digest))
}

// A claim is refused, repeated or admitted on the claims and releases already
// in its session, so they are proven before any of those outcomes. A new
// claim is not linked over an unproven release it depends on.
func TestSessionClaimProvesTheRecordsItDecidesOn(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	releasedSessionTask(t, s)
	successor := sessionRetirementTaskWithoutClaim(t, s)
	session := retirementSessionDirectory(s)
	claim := func() error { return successor.ClaimSession(handoffProvider, retirementConversation) }

	// Entering the session barriers its existing directory once, before any
	// record is read; the proof of what was read is the second barrier.
	s.SetFaultInjector(prooffixture.FailAfter(session, 1))
	err := claim()
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("claim over an unproven release = %v, want uncertain durability", err)
	}
	testfiles.RequireAbsent(t, filepath.Join(session, successor.TaskID+".claim.json"))
	testassert.Must(t, claim())

	refused := sessionRetirementTaskWithoutClaim(t, s)
	s.SetFaultInjector(prooffixture.FailAfter(session, 1))
	err = refused.ClaimSession(handoffProvider, retirementConversation)
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("refusal over an unproven active claim = %v, want uncertain durability only", err)
	}
	if err = refused.ClaimSession(handoffProvider, retirementConversation); !errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("claim against a proven active owner = %v, want %v", err, task.ErrSessionBusy)
	}
}

// A retired claimant stays released only through its retirement record, so a
// successor is admitted on that record only once it is proven.
func TestSessionClaimProvesTheRetirementThatReleasedItsPredecessor(t *testing.T) {
	s := retentionStore(t)
	retired := releasedSessionTask(t, s)
	_, err := s.RetireTaskContext(t.Context(), retired.TaskID, futureCutoff(), &retirementfixture.Guard{})
	testassert.Must(t, err)
	successor := sessionRetirementTaskWithoutClaim(t, s)
	claim := func() error { return successor.ClaimSession(handoffProvider, retirementConversation) }

	s.SetFaultInjector(prooffixture.FailRecords(retentionpath.Records(s.Root)))
	err = claim()
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("claim over an unproven retirement record = %v, want uncertain durability", err)
	}
	testfiles.RequireAbsent(t, filepath.Join(retirementSessionDirectory(s), successor.TaskID+".claim.json"))
	testassert.Must(t, claim())
}

// releaseFixture is a sealed, natively closed and published continuation
// whose claim awaits release.
func releaseFixture(t *testing.T, s *Store) (*TaskDir, *taskoutcome.OutcomeRecord) {
	t.Helper()
	td := sessionRetirementTask(t, s)
	executionfixture.Seal(t, td)
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredNative)
	return td, executionfixture.Collect(t, td.Collect)
}

func TestSessionReleaseProvesMismatchedTerminalDigest(t *testing.T) {
	for _, witness := range []string{"seal", "winner"} {
		t.Run(witness, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			td := sessionRetirementTask(t, store)
			executionfixture.Seal(t, td)
			var want error = task.ErrSessionBusy
			if witness == "winner" {
				executionfixture.Collect(t, td.Collect)
				want = task.ErrEvidenceFault
			}
			digest := taskdigest.ComputeSHA256([]byte("different terminal witness"))
			release := func() error { return td.ReleaseSession(handoffProvider, retirementConversation, digest) }
			probe := prooffixture.Fail(nil, []string{td.Dir})
			store.SetFaultInjector(probe)
			err := release()
			store.SetFaultInjector(nil)
			if probe.Failures() != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, want) {
				t.Errorf("unproven mismatch: %v with %d failed proofs", err, probe.Failures())
			}
			if err = release(); !errors.Is(err, want) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("proven mismatch: %v", err)
			}
			testfiles.RequireAbsent(t, filepath.Join(retirementSessionDirectory(store), td.TaskID+".release.json"))
		})
	}
}

// Release and a later claimant both rely on the previous task's winner.
// Proving the session directory alone cannot prove that winner.
func TestSessionRefusalProvesWinnerWithSymlinkedPayload(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td, outcome := releaseFixture(t, s)
	release := func() error {
		return td.ReleaseSession(handoffProvider, retirementConversation, outcome.EvidenceSHA256)
	}
	path := filepath.Join(td.Dir, outcome.Payload.Basename)
	check := func(act func() error, absent string) {
		t.Helper()
		testassert.Must(t, os.Rename(path, path+".original"))
		testassert.Must(t, os.Symlink(path+".original", path))
		probe := prooffixture.Fail(nil, []string{td.Dir})
		s.SetFaultInjector(probe)
		err := act()
		s.SetFaultInjector(nil)
		if probe.Failures() != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, syscall.ELOOP) {
			t.Errorf("failed proof of release witness: %v (failures=%d)", err, probe.Failures())
		}
		testfiles.RequireAbsent(t, absent)
		if err = act(); !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, syscall.ELOOP) {
			t.Fatalf("proven dependency fault: %v", err)
		}
		testfiles.RequireAbsent(t, absent)
		testassert.Must(t, os.Remove(path))
		testassert.Must(t, os.Rename(path+".original", path))
		testassert.Must(t, act())
	}
	dir := retirementSessionDirectory(s)
	check(release, filepath.Join(dir, td.TaskID+".release.json"))
	successor := sessionRetirementTaskWithoutClaim(t, s)
	check(func() error { return successor.ClaimSession(handoffProvider, retirementConversation) }, filepath.Join(dir, successor.TaskID+".claim.json"))
}

// A first release rests on the claims and releases it scanned, so the
// session directory is proven before the release is linked.
func TestFirstSessionReleaseProvesTheSessionBeforePublishing(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td, outcome := releaseFixture(t, s)
	dir := td.sessionDirectory(handoffProvider, retirementConversation)
	// Session setup barriers the directory once before the session lock is
	// held; the proof of what was read under the lock is the next barrier.
	s.SetFaultInjector(prooffixture.FailAfter(dir, 1))
	err := td.ReleaseSession(handoffProvider, retirementConversation, outcome.EvidenceSHA256)
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("release over an unproven session = %v", err)
	}
	testfiles.RequireAbsent(t, filepath.Join(dir, td.TaskID+".release.json"))
	testassert.Must(t, td.ReleaseSession(handoffProvider, retirementConversation, outcome.EvidenceSHA256))
}

// An existing release whose proof fails transiently stays uncertain; it is
// never read as an absent release and then refused as busy.
func TestExistingSessionReleaseKeepsAFailedProofUncertain(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td, outcome := releaseFixture(t, s)
	testassert.Must(t, td.ReleaseSession(handoffProvider, retirementConversation, outcome.EvidenceSHA256))
	cause := fmt.Errorf("barrier directory vanished: %w", fs.ErrNotExist)
	s.SetFaultInjector(prooffixture.FailOnce(filepath.Join(td.Dir, "outcome.json"), cause))
	err := td.ReleaseSession(handoffProvider, retirementConversation, outcome.EvidenceSHA256)
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("existing release over a failed proof = %v, want uncertain durability", err)
	}
	testassert.Must(t, td.ReleaseSession(handoffProvider, retirementConversation, outcome.EvidenceSHA256))
}

func TestClaimAfterReleaseSettlesFailedProofUnlock(t *testing.T) {
	s, prior, digest := claimedTerminalSession(t)
	const provider, conversation = "fixture:test", "release-contention"
	testassert.Must(t, prior.ReleaseSession(provider, conversation, digest))
	next := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	fault := &proofUnlockFailure{lockFault: lockFault{path: ".run.lock"}}
	s.SetFaultInjector(fault)
	err := next.ClaimSession(provider, conversation)
	s.SetFaultInjector(nil)
	if !errors.Is(err, unix.EIO) || fault.unlocks == 0 {
		t.Fatalf("proof unlock not reported: %v", err)
	}
	path := filepath.Join(next.sessionDirectory(provider, conversation), next.TaskID+".claim.json")
	if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("claim published without successful proof: %v", err)
	}
	if err = prior.runLock.LockEXNonblocking(); err != nil {
		t.Fatalf("private proof still holds the run lock: %v", err)
	}
	testassert.Must(t, prior.runLock.Unlock())
	testassert.Must(t, next.ClaimSession(provider, conversation))
}

// A file of another program does not make a conversation's folder used, so its
// first claim still creates the lock. Any other content without a lock is
// damage.
func TestFirstSessionClaimSkipsOnlyForeignFiles(t *testing.T) {
	for name, allowed := range map[string]bool{".DS_Store": true, "unexpected": false} {
		t.Run(name, func(t *testing.T) {
			s := storefixture.Open(t, InitStore)
			td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
			dir := td.sessionDirectory("fixture:test", "conversation")
			testassert.Must(t, os.MkdirAll(dir, 0o700))
			testassert.Must(t, os.WriteFile(filepath.Join(dir, name), []byte("stray"), 0o600))
			if err := td.ClaimSession("fixture:test", "conversation"); allowed != (err == nil) {
				t.Fatalf("claim = %v, want allowed %t", err, allowed)
			}
			if !allowed {
				testfiles.RequireAbsent(t, filepath.Join(dir, ".session.lock"))
			}
			if got := testfiles.Read(t, filepath.Join(dir, name)); string(got) != "stray" {
				t.Fatalf("file is now %q", got)
			}
		})
	}
}
