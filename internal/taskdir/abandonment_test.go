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
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stopinventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submitfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestAutomaticFenceCreatedTaskReplaysPermanentRefusal(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
	proven, digest, err := td.FenceUnlaunchedTaskContext(t.Context())
	testassert.Must(t, err)
	rows, err := td.ReadStopRecords()
	testassert.Must(t, err)
	if !proven || len(rows) != 1 || rows[0].Request.Cause != stoprecord.StopCauseAutomaticAbandonment {
		t.Fatalf("created task disposition: proven=%v digest=%q rows=%+v", proven, digest, rows)
	}
	request := rows[0].Request
	if request.NumericTaskID != nil || request.Deadline != "" || rows[0].Reply != nil || rows[0].Observation != nil {
		t.Fatalf("automatic refusal fabricated execution facts: %+v", rows[0])
	}
	data, err := controlrecord.MarshalCanonical(request)
	testassert.Must(t, err)
	if digest != taskdigest.ComputeSHA256(data) {
		t.Fatalf("reference=%q; want canonical request hash", digest)
	}
	peer, err := store.OpenTask(td.TaskID)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, peer.Close()) })
	again, second, err := peer.FenceUnlaunchedTaskContext(t.Context())
	testassert.Must(t, err)
	if !again || second != digest {
		t.Fatalf("reopened replay: proven=%v digest=%q", again, second)
	}
	if _, err = peer.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "late-plan", BootID: "late-boot", Deadline: time.Now().Add(time.Hour)}); !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("late lifetime intent: %v", err)
	}
	assertNoFabricatedExecution(t, td)
}

func assertNoFabricatedExecution(t *testing.T, td *TaskDir) {
	t.Helper()
	for _, name := range []string{"submit.json", "supervisor.ref.json", "provider.start", "provider.started.json", "provider.exit", "outcome.json", "result.txt", "publish.reject", filepath.Join(lifetimepath.Directory, lifetimepath.IntentName), filepath.Join(lifetimepath.Directory, lifetimepath.WorkerName), filepath.Join(lifetimepath.Directory, lifetimepath.TerminationName), filepath.Join(lifetimepath.Directory, lifetimepath.WorkerWaitName)} {
		if _, err := os.Lstat(filepath.Join(td.Dir, name)); !os.IsNotExist(err) {
			t.Fatalf("never-started disposition fabricated %s: %v", name, err)
		}
	}
}

func TestAutomaticFencePreservesExistingUserStop(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
	id := strings.Repeat("d", 32)
	permit, err := td.PrepareStop(id, "user", time.Time{})
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())
	before, err := os.ReadFile(filepath.Join(td.Dir, "stop", id+stopinventory.RequestSuffix))
	testassert.Must(t, err)
	proven, digest, err := td.FenceUnlaunchedTaskContext(t.Context())
	testassert.Must(t, err)
	if !proven || digest != taskdigest.ComputeSHA256(before) {
		t.Fatalf("existing user refusal: proven=%v digest=%q", proven, digest)
	}
	rows, err := td.ReadStopRecords()
	testassert.Must(t, err)
	if len(rows) != 1 || rows[0].Request.Cause != "user" {
		t.Fatalf("automatic path replaced existing user authority: %+v", rows)
	}
	assertNoFabricatedExecution(t, td)
}

func TestAutomaticFenceBlocksSubmissionAndExecutionEvidenceBeforeWrite(t *testing.T) {
	for _, state := range []string{"submission", "receipt", "started", "intent", "terminal"} {
		t.Run(state, func(t *testing.T) {
			fixtureStore := storefixture.Open(t, InitStore)
			td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
			prepareAutomaticFenceBlockedState(t, td, state)
			proven, digest, err := td.FenceUnlaunchedTaskContext(t.Context())
			testassert.Must(t, err)
			if proven || digest != "" {
				t.Fatalf("%s granted proof: %v %q", state, proven, digest)
			}
			rows, err := td.ReadStopRecords()
			testassert.Must(t, err)
			if len(rows) != 0 {
				t.Fatalf("%s was automatically stopped: %+v", state, rows)
			}
		})
	}
}

func prepareAutomaticFenceBlockedState(t *testing.T, td *TaskDir, state string) {
	t.Helper()
	switch state {
	case "submission", "receipt":
		submitfixture.Submit[*SubmissionPermit](t, td)
		if state == "receipt" {
			submitfixture.Receipt(t, td)
		}
	case "started", "terminal":
		start := executionfixture.Consume(t, td.PrepareStart)
		if state == "terminal" {
			testassert.Must(t, td.RecordStarted(0))
			testassert.Must(t, td.WriteRawFiles("answer", ""))
			_, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
			testassert.Must(t, err)
		}
		testassert.Must(t, start.Release())
		if state == "terminal" {
			_, cleanup, err := td.Collect(predicateref.FixturePredicateRef())
			testassert.Must(t, errors.Join(cleanup, err))
		}
	case "intent":
		lifetimefixture.PrepareIntent(t, td, time.Time{})
	}
}

func TestAutomaticFencePartialEvidenceNeverGrantsProof(t *testing.T) {
	for _, name := range []string{"brief.md", "task.json", "meta.json", "submit.json", "supervisor.ref.json", "provider.started.json", "provider.exit", "provider.ref.json", "outcome.json", filepath.Join(lifetimepath.Directory, lifetimepath.RegistrationName), filepath.Join("stop", strings.Repeat("d", 32)+stopinventory.ReplySuffix)} {
		t.Run(name, func(t *testing.T) {
			fixtureStore := storefixture.Open(t, InitStore)
			td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
			path := filepath.Join(td.Dir, name)
			if name == "brief.md" || name == "task.json" || name == "meta.json" {
				testassert.Must(t, os.Remove(path))
			} else {
				testassert.Must(t, os.MkdirAll(filepath.Dir(path), 0o700))
				testassert.Must(t, os.WriteFile(path, []byte("invalid evidence"), 0o600))
			}
			proven, digest, err := td.FenceUnlaunchedTaskContext(t.Context())
			if proven || digest != "" {
				t.Fatalf("partial %s granted proof: %v %q %v", name, proven, digest, err)
			}
			switch name {
			case "brief.md", "task.json", "meta.json", "submit.json", "outcome.json", filepath.Join(lifetimepath.Directory, lifetimepath.RegistrationName), filepath.Join("stop", strings.Repeat("d", 32)+stopinventory.ReplySuffix):
				if err == nil {
					t.Fatalf("partial %s did not surface its evidence fault", name)
				}
			}
			id := taskdigest.ComputeSHA256([]byte(stoprecord.StopCauseAutomaticAbandonment + ":" + td.TaskID))[:32]
			testfiles.RequireAbsent(t, filepath.Join(td.Dir, "stop", id+stopinventory.RequestSuffix))
		})
	}
}

func TestBudgetRequestAloneIsNotPermanentLaunchRefusal(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
	start := executionfixture.Consume(t, td.PrepareStart)
	testassert.Must(t, start.Release())
	permit, err := td.PrepareStop("budget", "budget", time.Now().Add(time.Minute))
	testassert.Must(t, err)
	testassert.Must(t, permit.Release())
	refused, err := td.TaskLaunchRefusedContext(t.Context())
	testassert.Must(t, err)
	if refused {
		t.Fatal("budget stop alone became a permanent refusal")
	}
	proven, digest, err := td.FenceUnlaunchedTaskContext(t.Context())
	testassert.Must(t, err)
	if proven || digest != "" {
		t.Fatal("started budget-stopped task proved never started")
	}
}

func TestAutomaticFenceCancelledContextDoesNotWrite(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	proven, digest, err := td.FenceUnlaunchedTaskContext(ctx)
	if proven || digest != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled fence: %v %q %v", proven, digest, err)
	}
	rows, err := td.ReadStopRecords()
	testassert.Must(t, err)
	if len(rows) != 0 {
		t.Fatal("cancelled caller wrote a refusal")
	}
}

func TestAutomaticFenceUnexplainedOutputRemainsUnproven(t *testing.T) {
	for _, name := range []string{filepath.Join("raw", "stdout"), filepath.Join("raw", "stderr"), "result.txt", "publish.reject"} {
		t.Run(name, func(t *testing.T) {
			fixtureStore := storefixture.Open(t, InitStore)
			td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
			path := filepath.Join(td.Dir, name)
			testassert.Must(t, os.MkdirAll(filepath.Dir(path), 0o700))
			testassert.Must(t, os.WriteFile(path, []byte("unexplained prior execution"), 0o600))
			proven, digest, err := td.FenceUnlaunchedTaskContext(t.Context())
			if proven || digest != "" {
				t.Fatalf("unexplained %s granted proof: %v %q %v", name, proven, digest, err)
			}
			rows, err := td.ReadStopRecords()
			testassert.Must(t, err)
			if len(rows) != 0 {
				t.Fatal("unexplained execution was automatically stopped")
			}
		})
	}
}

type automaticRefusalFault struct {
	faultfixture.BaseFaultInjector
	target  string
	phase   string
	fired   bool
	failure error
}

func (f *automaticRefusalFault) OnLink(_, destination string) error {
	if destination == f.target && f.phase == "absent" && !f.fired {
		f.fired = true
		return f.failure
	}
	return nil
}

func (f *automaticRefusalFault) OnAfterLinkDirBarrier(destination string) error {
	if destination != f.target || f.phase == "absent" || f.fired {
		return nil
	}
	f.fired = true
	switch f.phase {
	case "unreadable":
		return errors.Join(f.failure, os.WriteFile(destination, []byte("unreadable refusal"), 0o600))
	case "conflicting":
		data, err := os.ReadFile(destination)
		if err != nil {
			return err
		}
		var rival stoprecord.StopRequestRecord
		if err = controlrecord.DecodeStrict(data, &rival); err != nil {
			return err
		}
		rival.RequestedAt = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
		data, err = controlrecord.MarshalCanonical(rival)
		if err != nil {
			return err
		}
		return errors.Join(f.failure, os.WriteFile(destination, data, 0o600))
	default:
		return f.failure
	}
}

func TestAutomaticFenceAmbiguousWritesReadBackThroughProductionStore(t *testing.T) {
	for _, phase := range []string{"absent", "matching", "conflicting", "unreadable"} {
		t.Run(phase, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
			id := taskdigest.ComputeSHA256([]byte(stoprecord.StopCauseAutomaticAbandonment + ":" + td.TaskID))[:32]
			injected := errors.New("injected refusal persistence failure")
			hook := &automaticRefusalFault{target: filepath.Join(td.Dir, "stop", id+stopinventory.RequestSuffix), phase: phase, failure: injected}
			store.SetFaultInjector(hook)
			proven, digest, err := td.FenceUnlaunchedTaskContext(t.Context())
			if proven || digest != "" || !errors.Is(err, injected) {
				t.Fatalf("ambiguous %s granted proof: %v %q %v", phase, proven, digest, err)
			}
			if !hook.fired {
				t.Fatal("persistence injection did not run")
			}
			if phase == "conflicting" && !errors.Is(err, taskfault.ErrIdentityMismatch) {
				t.Fatalf("conflict not classified: %v", err)
			}
			if phase == "unreadable" {
				proven, digest, err = td.FenceUnlaunchedTaskContext(t.Context())
				if proven || digest != "" || err == nil {
					t.Fatalf("unreadable winner granted proof: %v %q %v", proven, digest, err)
				}
				return
			}
			assertAutomaticFenceRecoversWinner(t, td, id)
		})
	}
}

func assertAutomaticFenceRecoversWinner(t *testing.T, td *TaskDir, id string) {
	t.Helper()
	before, err := td.ReadStopRequest(id)
	testassert.Must(t, err)
	proven, digest, err := td.FenceUnlaunchedTaskContext(t.Context())
	testassert.Must(t, err)
	if !proven || digest == "" {
		t.Fatalf("durable winner not recovered: %v %q", proven, digest)
	}
	after, err := td.ReadStopRequest(id)
	testassert.Must(t, err)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("recovery replaced immutable winner")
	}
	assertNoFabricatedExecution(t, td)
}

func TestAutomaticAbandonmentRequiresConditionalWriterAndTruthfulFields(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
	if permit, err := td.PrepareStop(td.TaskID, stoprecord.StopCauseAutomaticAbandonment, time.Time{}); permit != nil || !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("general stop path asserted abandonment: %v %v", permit, err)
	}
	proven, _, err := td.FenceUnlaunchedTaskContext(t.Context())
	testassert.Must(t, err)
	if !proven {
		t.Fatal("conditional writer did not prove refusal")
	}
	rows, err := td.ReadStopRecords()
	testassert.Must(t, err)
	original := *rows[0].Request
	for _, field := range []string{"deadline", "target", "budget-id", "unknown-cause"} {
		candidate := original
		switch field {
		case "deadline":
			candidate.Deadline = time.Now().UTC().Format(time.RFC3339Nano)
		case "target":
			id := int64(7)
			candidate.NumericTaskID = &id
		case "budget-id":
			candidate.RequestID = "budget"
		case "unknown-cause":
			candidate.Cause = "unknown"
		}
		if err = stoprecord.ValidateStopRequestRecord(&candidate); err == nil {
			t.Fatalf("invalid automatic refusal accepted: %s", field)
		}
	}
}

func TestAutomaticFenceBusyLeasesDoNotWriteRefusal(t *testing.T) {
	for _, held := range []string{"admission", "run", "lifetime"} {
		t.Run(held, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
			peer, err := store.OpenTask(td.TaskID)
			testassert.Must(t, err)
			t.Cleanup(func() { testassert.Must(t, peer.Close()) })
			var release func() error
			switch held {
			case "admission":
				testassert.Must(t, peer.admissionLock.LockEXNonblocking())
				release = peer.admissionLock.Unlock
			case "run":
				// This is the no-start window: a live runner owner without provider.start.
				testassert.Must(t, peer.runLock.LockEXNonblocking())
				release = peer.runLock.Unlock
			case "lifetime":
				owner, ownerErr := ownerlease.Acquire(t.Context(), t, peer.AcquireLifetimeOwner)
				testassert.Must(t, ownerErr)
				release = owner.Release
			}
			t.Cleanup(func() { testassert.Must(t, release()) })
			proven, digest, err := td.FenceUnlaunchedTaskContext(t.Context())
			testassert.Must(t, err)
			if proven || digest != "" {
				t.Fatalf("held %s granted proof", held)
			}
			rows, err := td.ReadStopRecords()
			testassert.Must(t, err)
			if len(rows) != 0 {
				t.Fatalf("held %s was stopped", held)
			}
			testassert.Must(t, release())
			proven, _, err = td.FenceUnlaunchedTaskContext(t.Context())
			testassert.Must(t, err)
			if !proven {
				t.Fatalf("released %s still blocked", held)
			}
		})
	}
}

type automaticRefusalGate struct {
	faultfixture.BaseFaultInjector
	entered   chan struct{}
	release   chan struct{}
	once      sync.Once
	afterLink bool
}

func (g *automaticRefusalGate) OnLink(_, destination string) error {
	if !g.afterLink && strings.HasSuffix(destination, stopinventory.RequestSuffix) {
		g.once.Do(func() { close(g.entered) })
		<-g.release
	}
	return nil
}

func (g *automaticRefusalGate) OnAfterLinkDirBarrier(destination string) error {
	if g.afterLink && strings.HasSuffix(destination, stopinventory.RequestSuffix) {
		g.once.Do(func() { close(g.entered) })
		<-g.release
	}
	return nil
}

type automaticFenceResult struct {
	proven bool
	digest string
	err    error
}

func TestAutomaticFenceKeepsLifetimeAndRunThroughWriteAndProof(t *testing.T) {
	for _, phase := range []string{"before-write", "after-write"} {
		t.Run(phase, func(t *testing.T) { assertAutomaticFenceCriticalSection(t, phase == "after-write") })
	}
}

func assertAutomaticFenceCriticalSection(t *testing.T, afterLink bool) {
	t.Helper()
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
	peer, err := store.OpenTask(td.TaskID)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, peer.Close()) })
	gate := &automaticRefusalGate{entered: make(chan struct{}), release: make(chan struct{}), afterLink: afterLink}
	store.SetFaultInjector(gate)
	result := make(chan automaticFenceResult, 1)
	done := make(chan struct{})
	var release sync.Once
	t.Cleanup(func() {
		release.Do(func() { close(gate.release) })
		select {
		case <-done:
		case <-time.After(hanglimit.Duration):
			t.Error("automatic fence did not join after gate release")
		}
	})
	go func() {
		defer close(done)
		proven, digest, fenceErr := td.FenceUnlaunchedTaskContext(t.Context())
		result <- automaticFenceResult{proven, digest, fenceErr}
	}()
	select {
	case <-gate.entered:
	case finished := <-result:
		t.Fatalf("fence returned before the write gate: %+v", finished)
	case <-time.After(hanglimit.Duration):
		t.Fatal("fence did not reach the write gate")
	}
	assertAutomaticFenceExcludesOtherOwners(t, peer)
	id := taskdigest.ComputeSHA256([]byte(stoprecord.StopCauseAutomaticAbandonment + ":" + peer.TaskID))[:32]
	path := filepath.Join(peer.Dir, "stop", id+stopinventory.RequestSuffix)
	if afterLink {
		_, err = os.Lstat(path)
		testassert.Must(t, err)
	} else {
		testfiles.RequireAbsent(t, path)
	}
	release.Do(func() { close(gate.release) })
	finished := <-result
	testassert.Must(t, finished.err)
	if !finished.proven || finished.digest == "" {
		t.Fatalf("fence result: %+v", finished)
	}
	if _, err = peer.PrepareStart(0); !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("late Start was not fenced: %v", err)
	}
	_, meta, err := peer.PreparedRecords()
	testassert.Must(t, err)
	if _, err = peer.PrepareSubmission(meta.SupervisorConfig); !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("late submission was not fenced: %v", err)
	}
	assertNoFabricatedExecution(t, td)
}

func assertAutomaticFenceExcludesOtherOwners(t *testing.T, peer *TaskDir) {
	t.Helper()
	owner, err := peer.TryAcquireLifetimeOwnerContext(t.Context())
	if owner != nil {
		testassert.Must(t, owner.Release())
	}
	if !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("lifetime owner escaped pre-write fence: %v", err)
	}
	if permit, startErr := peer.PrepareStart(0); !errors.Is(startErr, task.ErrLockBusy) {
		if permit != nil {
			testassert.Must(t, permit.Release())
		}
		t.Fatalf("Start escaped pre-write run fence: %v", startErr)
	}
	_, meta, err := peer.PreparedRecords()
	testassert.Must(t, err)
	if permit, submitErr := peer.PrepareSubmission(meta.SupervisorConfig); !errors.Is(submitErr, task.ErrLockBusy) {
		if permit != nil {
			testassert.Must(t, permit.Release())
		}
		t.Fatalf("submission escaped pre-write admission fence: %v", submitErr)
	}
}

func TestAutomaticFenceReferencesValidatedExistingOutcomeOnlyAfterIdleProof(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
	userID := strings.Repeat("d", 32)
	stop, err := td.PrepareStop(userID, "user", time.Time{})
	testassert.Must(t, err)
	testassert.Must(t, stop.Release())
	// Populate an older winner that the canonical reader accepts without a
	// provider-start record. Its payload/raw facts are explicit fixture inputs;
	// no lifetime termination or worker completion is asserted.
	before := existingUnstartedOutcomeFixture(t, td)
	peer, err := store.OpenTask(td.TaskID)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, peer.Close()) })
	testassert.Must(t, peer.runLock.LockEXNonblocking())
	proven, digest, err := td.FenceUnlaunchedTaskContext(t.Context())
	testassert.Must(t, err)
	if proven || digest != "" {
		t.Fatal("outcome existence alone bypassed run ownership")
	}
	testassert.Must(t, peer.runLock.Unlock())
	proven, digest, err = td.FenceUnlaunchedTaskContext(t.Context())
	testassert.Must(t, err)
	if !proven || digest != taskdigest.ComputeSHA256(before) {
		t.Fatalf("outcome reference: %v %q", proven, digest)
	}
	after, err := os.ReadFile(filepath.Join(td.Dir, "outcome.json"))
	testassert.Must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("fence replaced the validated terminal winner")
	}
	records, err := td.ReadStopRecords()
	testassert.Must(t, err)
	if len(records) != 1 || records[0].Request.RequestID != userID {
		t.Fatal("outcome fence created another refusal request")
	}
}

func existingUnstartedOutcomeFixture(t *testing.T, td *TaskDir) []byte {
	t.Helper()
	_, meta, specHash, metaHash, err := td.PreparedIdentity()
	testassert.Must(t, err)
	testassert.Must(t, td.initializeRaw())
	emptySHA := taskdigest.ComputeSHA256(nil)
	manifest := []rawmanifest.RawManifestEntry{
		{Path: "raw/stderr", Size: 0, SHA256: emptySHA},
		{Path: "raw/stdout", Size: 0, SHA256: emptySHA},
	}
	manifestData, err := controlrecord.MarshalCanonical(manifest)
	testassert.Must(t, err)
	payload := []byte("previously refused admission")
	testassert.Must(t, os.WriteFile(filepath.Join(td.Dir, "publish.reject"), payload, 0o600))
	outcome := taskoutcome.OutcomeRecord{
		SchemaVersion: task.SchemaVersion, RootID: td.store.RootID, TaskID: td.TaskID,
		SpecSHA256: specHash, MetaSHA256: metaHash, Verdict: task.VerdictRejected,
		EvidenceSHA256: taskdigest.ComputeSHA256(manifestData), Predicate: meta.Predicate,
		Payload: taskpayload.PayloadDescriptor{Basename: "publish.reject", Length: int64(len(payload)), SHA256: taskdigest.ComputeSHA256(payload)},
	}
	testassert.Must(t, taskoutcome.ValidateOutcomeRecord(&outcome))
	testassert.Must(t, td.commitRecord("outcome.json", outcome))
	data, err := controlrecord.MarshalCanonical(outcome)
	testassert.Must(t, err)
	return data
}

func TestAutomaticAbandonmentRefusesFreshLaunchWithoutUserCancellation(t *testing.T) {
	fixtureStore := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, fixtureStore.RootID, fixtureStore.CreateTask)
	proven, _, err := td.FenceUnlaunchedTaskContext(t.Context())
	testassert.Must(t, err)
	if !proven {
		t.Fatal("created task was not fenced")
	}
	refused, err := td.TaskLaunchRefusedContext(t.Context())
	testassert.Must(t, err)
	if !refused {
		t.Fatal("automatic abandonment did not permanently refuse launch")
	}
	user, err := td.UserStopRequestedContext(t.Context())
	testassert.Must(t, err)
	if user {
		t.Fatal("automatic abandonment fabricated a user cancellation")
	}
	_, meta, err := td.PreparedRecords()
	testassert.Must(t, err)
	if _, err = td.PrepareSubmission(meta.SupervisorConfig); !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("submission after abandonment: %v", err)
	}
	if _, err = td.PrepareStart(0); !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("start after abandonment: %v", err)
	}
}

// An automatic abandonment request whose different winner cannot be proven
// is uncertain, not a mismatch; once proven it is a mismatch.
func TestAutomaticAbandonmentMismatchFollowsTheWinnerProof(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	testassert.Must(t, td.recordAutomaticAbandonmentContext(t.Context()))
	// The candidate's request time differs from the recorded winner's.
	fault := &prooffixture.WinnerFault{}
	s.SetFaultInjector(fault)
	err := td.recordAutomaticAbandonmentContext(t.Context())
	s.SetFaultInjector(nil)
	prooffixture.RequireUnproven(t, "automatic abandonment", err, fault)
	if err = td.recordAutomaticAbandonmentContext(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("automatic abandonment over a proven different winner = %v, want an identity mismatch", err)
	}
}
