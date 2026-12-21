package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/bindingfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/instancefile"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/originfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/socketfixture"
)

// The resident's real self identity and canonical serving-release owner supply
// this fixture. It starts no daemon and claims no daemon Wait custody.
func TestProducerRuntimeRestartDoesNotReplaceLiveReleasedSuccessor(t *testing.T) {
	store, request, host := releasedRuntimeSuccessorFixture(t)
	starts := 0
	attempt, err := producerInvocation(t).establishOutside(t.Context(), store, request, host, producerNative{start: func(*exec.Cmd) error {
		starts++
		return errors.New("unexpected native Start")
	}})
	ownProducerAttempt(t, attempt)
	if !errors.Is(err, infraprotocol.ErrOwnerBusy) || starts != 0 || host.calls != 0 {
		t.Fatalf("live released successor was replaced: starts=%d prepares=%d err=%v", starts, host.calls, err)
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if _, err = reader.ReadInfrastructureRecordContext(t.Context(), recordpath.IntentName(3)); !task.RecordAbsent(err) {
		t.Fatalf("refusal accepted a replacement intent: %v", err)
	}
}

func releasedRuntimeSuccessorFixture(t *testing.T) (*taskdir.Store, EstablishmentRequest, *producerTestHost) {
	t.Helper()
	requireComponentEntryTestHost(t)
	initial, err := taskdir.InitStore(socketfixture.TempRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := initial.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	journal, lease := journalFixtureWithStore(t, initial)
	f := producerFixtureWithJournal(t, journal, lease)
	original := seedProducerIntent(t, f, 1, true)
	from := startupfixture.SettlementReference(t, original)
	if _, _, settleErr := f.journal.settleStartup(t.Context(), f.lease, from); settleErr != nil {
		t.Fatal(settleErr)
	}
	intent := journalIntent(t, f.journal, 2)
	intent.Inputs.Context, intent.Inputs.Artifacts = original.Inputs.Context, f.host.artifacts
	intent.Inputs.Initial = infrastartup.InitialOperation{Kind: infrastartup.InitialRuntimeRestart, RestartFrom: from}
	intent.Inputs.RuntimeProducer = infrastartup.ProducerOutside
	intent.AcceptedAt, intent.Deadline = time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano), time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)
	startupfixture.RefreshIntentDigest(t, &intent)
	requireJournalPut(t, f.journal, f.lease, intent)
	operation, err := newRootOwnerOperation(intent, f.request.Context)
	if err != nil {
		t.Fatal(err)
	}
	entry := &ownedResidentEntry{store: f.journal.store, journal: f.journal, lease: f.lease, operation: operation}
	t.Cleanup(func() {
		if closeErr := entry.closeContext(context.Background()); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = entry.assumeAndPublish(t.Context(), startupfixture.SettlementReference(t, intent)); err != nil {
		t.Fatal(err)
	}
	if released, releaseErr := entry.releaseServingContext(t.Context()); releaseErr != nil || !released {
		t.Fatalf("release serving while exact resident remains live: %t %v", released, releaseErr)
	}
	store, err := taskdir.OpenStore(f.journal.pin.Root())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	request := f.request
	request.Initial = intent.Inputs.Initial
	return store, request, f.host
}

func seedProducerInitialIntent(t *testing.T, f producerDataFixture, initial infrastartup.InitialOperation) infrastartup.StartupIntent {
	t.Helper()
	intent := journalIntent(t, f.journal, 1)
	intent.Inputs.Artifacts = f.host.artifacts
	reference, _, err := f.journal.stageContext(t.Context(), f.request.Context)
	if err != nil {
		t.Fatal(err)
	}
	intent.Inputs.Context, intent.Inputs.Initial = reference, initial
	intent.Protocol = infraprotocol.RecordProtocolVersion
	intent.AcceptedAt = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	intent.Deadline = time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)
	startupfixture.RefreshIntentDigest(t, &intent)
	requireJournalPut(t, f.journal, f.lease, intent)
	return intent
}

func TestProducerInitialOperationAcceptance(t *testing.T) {
	for index := range startupfixture.InitialOperationFixtures(t, originfixture.OriginTestRootID) {
		f := producerFixture(t)
		operation := startupfixture.InitialOperationFixtures(t, f.journal.pin.RootID())[index]
		releaseProducerFixtureLease(t, f)
		request := f.request
		request.Initial = operation
		refusal := errors.New("refuse before native Start")
		starts := 0
		attempt, err := producerInvocation(t).establishOutside(t.Context(), f.journal.store, request, f.host, producerNative{start: func(*exec.Cmd) error {
			starts++
			return refusal
		}})
		ownProducerAttempt(t, attempt)
		if !errors.Is(err, refusal) || attempt == nil || starts != 1 || f.host.calls != 1 {
			t.Fatalf("operation=%+v acceptance: starts=%d prepare=%d err=%v", operation, starts, f.host.calls, err)
		}
		stored, err := f.journal.readIntent(t.Context(), 1)
		if err != nil {
			t.Fatal(err)
		}
		wantInitial := operation
		if operation.Kind == infrastartup.InitialEnsureOwn {
			wantInitial = infrastartup.InitialOperation{}
		}
		wantProtocol := infraprotocol.RecordProtocolVersion
		if stored.Protocol != wantProtocol || stored.Inputs.Initial != wantInitial || request.Initial != operation {
			t.Fatalf("accepted operation changed: protocol=%d initial=%+v", stored.Protocol, stored.Inputs.Initial)
		}
		if stored.Deadline != request.Deadline.UTC().Format(time.RFC3339Nano) {
			t.Fatal("acceptance changed request deadline")
		}
	}
}

func TestProducerInitialOperationRefusedBeforeWrites(t *testing.T) {
	for _, name := range []string{"unknown", "wrong-root", "own-subject"} {
		t.Run(name, func(t *testing.T) {
			f := producerFixture(t)
			releaseProducerFixtureLease(t, f)
			before := producerBudgetTree(t, f.journal.pin.Root())
			request := f.request
			source, _ := bindingfixture.SavedBindingSourceFixture(t, infrabinding.SavedBindingTaskMetadata)
			source.RootID = f.journal.pin.RootID()
			switch name {
			case "unknown":
				request.Initial.Kind = "unknown"
			case "wrong-root":
				source.RootID = strings.Repeat("f", 32)
				request.Initial = infrastartup.InitialOperation{Kind: infrastartup.InitialRecoverSaved, Source: source}
			case "own-subject":
				request.Initial = infrastartup.InitialOperation{Kind: infrastartup.InitialEnsureOwn, Source: source}
			}
			attempt, err := producerInvocation(t).EstablishOutside(t.Context(), f.journal.store, request, f.host)
			ownProducerAttempt(t, attempt)
			if !errors.Is(err, infraorigin.ErrIdentity) || attempt != nil || f.host.calls != 0 {
				t.Fatalf("invalid purpose accepted: attempt=%t prepare=%d err=%v", attempt != nil, f.host.calls, err)
			}
			if !maps.Equal(before, producerBudgetTree(t, f.journal.pin.Root())) {
				t.Fatal("invalid purpose changed target bytes, modes or modification times")
			}
		})
	}
}

func TestProducerPendingInitialOperationMatch(t *testing.T) {
	for _, free := range []bool{false, true} {
		for _, change := range []string{"same", "purpose", "subject"} {
			t.Run(change+"/free="+map[bool]string{false: "false", true: "true"}[free], func(t *testing.T) {
				checkProducerPendingInitialOperation(t, free, change)
			})
		}
	}
}

func checkProducerPendingInitialOperation(t *testing.T, free bool, change string) {
	t.Helper()
	f := producerFixture(t)
	source, _ := bindingfixture.SavedBindingSourceFixture(t, infrabinding.SavedBindingTaskStop)
	source.RootID = f.journal.pin.RootID()
	initial := infrastartup.InitialOperation{Kind: infrastartup.InitialRecoverSaved, Source: source}
	intent := seedProducerInitialIntent(t, f, initial)
	if free {
		releaseProducerFixtureLease(t, f)
	}
	request := f.request
	request.Initial, request.Deadline = initial, time.Now().Add(30*time.Second)
	switch change {
	case "purpose":
		request.Initial = infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn}
	case "subject":
		request.Initial.Source.RecordID = "budget"

	}
	attempt, err := producerInvocation(t).EstablishOutside(t.Context(), f.journal.store, request, f.host)
	ownProducerAttempt(t, attempt)
	requireProducerPendingOutcome(t, change, attempt, err)
	if attempt != nil && attempt.intent != intent {
		t.Fatal("join changed accepted intent or original deadline")
	}
	stored, readErr := f.journal.readIntent(t.Context(), 1)
	if readErr != nil || stored != intent || f.host.calls != 0 {
		t.Fatalf("pending attempt changed: prepare=%d err=%v", f.host.calls, readErr)
	}
	if _, readErr = f.journal.readIntent(t.Context(), 2); !task.RecordAbsent(readErr) {
		t.Fatalf("join accepted a successor: %v", readErr)
	}
}

func requireProducerPendingOutcome(t *testing.T, change string, attempt *StartupAttempt, err error) {
	t.Helper()
	if change == "same" {
		if err != nil || attempt == nil || attempt.NativeCompletion() != nil {
			t.Fatalf("matching purpose did not join unchanged attempt: %v", err)
		}
		return
	}
	want := task.ErrLockBusy
	if !errors.Is(err, want) || attempt != nil {
		t.Fatalf("mismatch outcome: attempt=%t err=%v want=%v", attempt != nil, err, want)
	}
}

func TestProducerExplicitOwnJoinsLegacyPending(t *testing.T) {
	f := producerFixture(t)
	intent := seedProducerIntent(t, f, 1, false)
	request := f.request
	request.Initial.Kind = infrastartup.InitialEnsureOwn
	attempt, err := producerInvocation(t).EstablishOutside(t.Context(), f.journal.store, request, f.host)
	ownProducerAttempt(t, attempt)
	if err != nil || attempt == nil || attempt.intent != intent || f.host.calls != 0 {
		t.Fatalf("explicit Own did not join legacy acceptance: %v", err)
	}
}

type contextLinkCounter struct {
	faultfixture.BaseFaultInjector
	links int
}

func (c *contextLinkCounter) OnLink(_, dest string) error {
	name := filepath.Base(dest)
	if strings.HasPrefix(name, "context-") || strings.HasPrefix(name, "envchunk-") {
		c.links++
	}
	return nil
}

func countContextLinks(t *testing.T, store *taskdir.Store) *contextLinkCounter {
	t.Helper()
	counter := &contextLinkCounter{}
	store.SetFaultInjector(counter)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	return counter
}

func TestElectionContextReusesCoveringStagedProof(t *testing.T) {
	f := producerFixture(t)
	staged, err := StageLaunchContextForEstablishment(t.Context(), f.journal.store, f.request.Context)
	if err != nil {
		t.Fatal(err)
	}
	request := f.request
	request.Staged = staged
	counter := countContextLinks(t, f.journal.store)
	reference, err := (&StartupAttempt{journal: f.journal}).electionContext(t.Context(), request)
	if err != nil || reference != staged.Reference() {
		t.Fatalf("covered election context = %+v, %v", reference, err)
	}
	if counter.links != 0 {
		t.Fatalf("covered context was republished %d times", counter.links)
	}
}

func TestElectionContextStagesWithoutCoveringProof(t *testing.T) {
	f := producerFixture(t)
	other := f.request.Context.Clone()
	other.ControlEnvironment = append(other.ControlEnvironment, "DELEGATE_TEST_OTHER_CONTEXT=1")
	otherProof, err := StageLaunchContextForEstablishment(t.Context(), f.journal.store, other)
	if err != nil {
		t.Fatal(err)
	}
	for name, proof := range map[string]StagedLaunchContext{"absent": {}, "other-context": otherProof} {
		t.Run(name, func(t *testing.T) {
			request := f.request
			request.Staged = proof
			counter := countContextLinks(t, f.journal.store)
			reference, err := (&StartupAttempt{journal: f.journal}).electionContext(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			if err = reference.ValidateContext(f.request.Context, f.journal.pin.Root(), f.journal.pin.RootID()); err != nil {
				t.Fatalf("election staged the wrong context: %v", err)
			}
			if counter.links == 0 {
				t.Fatal("uncovered context was not staged by election")
			}
		})
	}
}

func TestStageLaunchContextForEstablishmentMintsNoProofOnFailure(t *testing.T) {
	f := producerFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	staged, err := StageLaunchContextForEstablishment(ctx, f.journal.store, f.request.Context)
	if err == nil {
		t.Fatal("canceled staging succeeded")
	}
	if staged.covers(f.journal.pin, f.request.Context) {
		t.Fatal("failed staging minted a covering proof")
	}
}

func TestProducerStagedProofWithMissingContextNeverStarts(t *testing.T) {
	f := producerFixture(t)
	releaseProducerFixtureLease(t, f)
	staged, err := StageLaunchContextForEstablishment(t.Context(), f.journal.store, f.request.Context)
	if err != nil {
		t.Fatal(err)
	}
	name, err := recordpath.ContextName(staged.Reference())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(f.journal.store.Root, "infrastructure", name)); err != nil {
		t.Fatal(err)
	}
	request := f.request
	request.Staged = staged
	starts := 0
	attempt, err := producerInvocation(t).establishOutside(t.Context(), f.journal.store, request, f.host, producerNative{start: func(*exec.Cmd) error { starts++; return errors.New("unexpected Start") }})
	ownProducerAttempt(t, attempt)
	if err == nil || starts != 0 {
		t.Fatalf("missing staged context: starts=%d err=%v", starts, err)
	}
}

func TestWarmOwnerPublishedRootRequiresContactForEachContext(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(map[bool]string{false: "C1", true: "C2"}[changed], func(t *testing.T) {
			f := producerFixture(t)
			intent := seedProducerIntent(t, f, 1, false)
			seedWarmOwnerEvidence(t, f, intent, false)
			if changed {
				f.request.Context.ControlEnvironment = []string{"WARM_OWNER_CONTEXT=C2"}
			}
			before := producerBudgetTree(t, f.journal.pin.Root())
			starts := 0
			attempt, err := producerInvocation(t).establishOutside(t.Context(), f.journal.store, f.request, f.host, producerNative{start: func(*exec.Cmd) error { starts++; return errors.New("unexpected Start") }})
			ownProducerAttempt(t, attempt)
			var contact *OwnerContactRequiredError
			if !errors.As(err, &contact) || contact.Startup != startupfixture.SettlementReference(t, intent) || attempt != nil || starts != 0 || f.host.calls != 0 {
				t.Fatalf("published owner failed contact selection: attempt=%t starts=%d prepares=%d err=%v", attempt != nil, starts, f.host.calls, err)
			}
			if !maps.Equal(before, producerBudgetTree(t, f.journal.pin.Root())) {
				t.Fatal("contact selection mutated immutable owner evidence")
			}
		})
	}
}

func TestWarmOwnerPendingContextsRemainStrictAndPreserveDeadline(t *testing.T) {
	for _, assumed := range []bool{false, true} {
		t.Run(map[bool]string{false: "pending", true: "assumed-unpublished"}[assumed], func(t *testing.T) {
			exerciseWarmOwnerPendingContexts(t, assumed)
		})
	}
}

func exerciseWarmOwnerPendingContexts(t *testing.T, assumed bool) {
	t.Helper()
	f := producerFixture(t)
	intent := seedProducerIntent(t, f, 1, false)
	if assumed {
		assumption, _ := evidenceForIntent(t, intent)
		if created, err := f.journal.putAssumption(t.Context(), f.lease, assumption); err != nil || !created {
			t.Fatalf("assume pending fixture: %t %v", created, err)
		}
	}
	joined, err := producerInvocation(t).EstablishOutside(t.Context(), f.journal.store, f.request, f.host)
	ownProducerAttempt(t, joined)
	if err != nil || joined == nil || joined.intent != intent || joined.NativeCompletion() != nil {
		t.Fatalf("matching pending context changed birth/deadline: %v", err)
	}
	f.request.Context.ControlEnvironment = []string{"WARM_OWNER_CONTEXT=C2"}
	attempt, err := producerInvocation(t).EstablishOutside(t.Context(), f.journal.store, f.request, f.host)
	ownProducerAttempt(t, attempt)
	var contact *OwnerContactRequiredError
	if !errors.Is(err, task.ErrLockBusy) || errors.As(err, &contact) || errors.Is(err, infraprotocol.ErrOwnerIncompatible) || attempt != nil || f.host.calls != 0 {
		t.Fatalf("different pending context joined or contacted: attempt=%t err=%v", attempt != nil, err)
	}
	stored, readErr := f.journal.readIntent(t.Context(), intent.Sequence)
	if readErr != nil || stored != intent {
		t.Fatalf("pending refusal changed original birth/deadline: %v", readErr)
	}
}

func TestWarmOwnerAbsentOwnerNeverContactsOrElects(t *testing.T) {
	for _, fault := range []string{"absent"} {
		t.Run(fault, func(t *testing.T) {
			f := producerFixture(t)
			intent := seedProducerIntent(t, f, 1, false)
			seedWarmOwnerEvidence(t, f, intent, fault == "absent")
			want := task.ErrLockBusy
			before := producerBudgetTree(t, f.journal.pin.Root())
			starts := 0
			attempt, err := producerInvocation(t).establishOutside(t.Context(), f.journal.store, f.request, f.host, producerNative{start: func(*exec.Cmd) error { starts++; return errors.New("unexpected Start") }})
			ownProducerAttempt(t, attempt)
			var contact *OwnerContactRequiredError
			if !errors.Is(err, want) || errors.As(err, &contact) || attempt != nil || starts != 0 || f.host.calls != 0 {
				t.Fatalf("unsafe %s result: attempt=%t starts=%d prepares=%d err=%v", fault, attempt != nil, starts, f.host.calls, err)
			}
			if !maps.Equal(before, producerBudgetTree(t, f.journal.pin.Root())) {
				t.Fatal("refusal changed durable startup or created settlement")
			}
		})
	}
}

func seedWarmOwnerEvidence(t *testing.T, f producerDataFixture, intent infrastartup.StartupIntent, absent bool) {
	t.Helper()
	assumption, publication := evidenceForIntent(t, intent)
	if absent {
		process := absentWarmOwnerProcess(t)
		assumption.Process = infrastartup.ProcessIdentity{PID: process.PID(), StartToken: process.StartToken()}
		var err error
		publication.AssumptionSHA256, err = assumption.Digest(intent)
		if err != nil {
			t.Fatal(err)
		}
		// Historical records name an exactly observed, already joined child.
		// Keeping the instance lease occupied must still prohibit election.
		if err = f.journal.control.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
			if _, putErr := tx.Put(recordpath.AssumptionName(intent.Sequence), assumption); putErr != nil {
				return putErr
			}
			_, putErr := tx.Put(recordpath.PublicationName(intent.Sequence), publication)
			return putErr
		}); err != nil {
			t.Fatal(err)
		}
		return
	}
	if created, err := f.journal.putAssumption(t.Context(), f.lease, assumption); err != nil || !created {
		t.Fatalf("publish live assumption: %t %v", created, err)
	}
	if created, err := f.journal.putPublication(t.Context(), f.lease, publication); err != nil || !created {
		t.Fatalf("publish live owner: %t %v", created, err)
	}
}

func TestWarmOwnerFreePendingContextMismatchRemainsBusy(t *testing.T) {
	f := producerFixture(t)
	intent := seedProducerIntent(t, f, 1, false)
	releaseProducerFixtureLease(t, f)
	f.request.Context.ControlEnvironment = []string{"WARM_OWNER_CONTEXT=C2"}
	before := producerBudgetTree(t, f.journal.pin.Root())
	starts := 0
	attempt, err := producerInvocation(t).establishOutside(t.Context(), f.journal.store, f.request, f.host, producerNative{start: func(*exec.Cmd) error { starts++; return errors.New("unexpected Start") }})
	ownProducerAttempt(t, attempt)
	var contact *OwnerContactRequiredError
	if !errors.Is(err, task.ErrLockBusy) || errors.As(err, &contact) || attempt != nil || f.host.calls != 0 || starts != 0 {
		t.Fatalf("free pending C1 accepted different C2: attempt=%t starts=%d prepares=%d err=%v", attempt != nil, starts, f.host.calls, err)
	}
	stored, readErr := f.journal.readIntent(t.Context(), intent.Sequence)
	if readErr != nil || stored != intent || !maps.Equal(before, producerBudgetTree(t, f.journal.pin.Root())) {
		t.Fatalf("free pending refusal renewed deadline or changed durable startup: %v", readErr)
	}
}

func absentWarmOwnerProcess(t *testing.T) processidentity.ProcessRef {
	t.Helper()
	executable, err := exec.LookPath("cat")
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable)
	var input, release *os.File
	waited := false
	closePipe := func(file *os.File) error {
		if file == nil {
			return nil
		}
		return file.Close()
	}
	t.Cleanup(func() {
		if closeErr := errors.Join(closePipe(release), closePipe(input)); closeErr != nil {
			t.Error(closeErr)
		}
		if !waited && command.Process != nil {
			if waitErr := command.Wait(); waitErr != nil {
				t.Error(waitErr)
			}
		}
	})
	input, release, err = os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	command.Stdin = input
	if err = command.Start(); err != nil {
		t.Fatal(err)
	}
	closeErr := input.Close()
	input = nil
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	process, observeErr := processwatch.ObserveStartedProcess(command.Process.Pid)
	releaseErr := release.Close()
	release = nil
	waitErr := command.Wait()
	waited = true
	if observeErr != nil || releaseErr != nil || waitErr != nil {
		t.Fatalf("native incarnation observation/release/join: %v %v %v", observeErr, releaseErr, waitErr)
	}
	present, err := processwatch.ProcessPresent(process)
	if err != nil || present {
		t.Fatalf("exact joined child not absent: %t %v", present, err)
	}
	return process
}

// This historical format is independent of the current installed-role type.
// Its executable digests are recorded fixture data, never observations of programs.
type legacyStartupArtifacts struct {
	Runner       string `json:"runner"`
	RunnerSHA256 string `json:"runner_sha256"`
	Client       string `json:"client"`
	ClientSHA256 string `json:"client_sha256"`
	Daemon       string `json:"daemon"`
	DaemonSHA256 string `json:"daemon_sha256"`
}

type legacyStartupInputs struct {
	Kind       infrastartup.StartupKind           `json:"kind"`
	Root       string                             `json:"root"`
	RootID     string                             `json:"root_id"`
	BootID     string                             `json:"boot_id"`
	RootDevice uint64                             `json:"root_device"`
	RootInode  uint64                             `json:"root_inode"`
	Artifacts  legacyStartupArtifacts             `json:"artifacts"`
	Context    infralaunch.LaunchContextReference `json:"launch_context"`
}

func TestStartupHistoricalExecutableRecordsRefuseWithoutReplay(t *testing.T) {
	f := producerFixture(t)
	intent := journalIntent(t, f.journal, 1)
	input := intent.Inputs
	legacy := legacyStartupInputs{
		Kind: input.Kind, Root: input.Root, RootID: input.RootID, BootID: input.BootID, RootDevice: input.RootDevice, RootInode: input.RootInode,
		Artifacts: legacyStartupArtifacts{Runner: input.Artifacts.Runner, RunnerSHA256: strings.Repeat("a", 64), Client: filepath.Join(input.Root, "pueue"), ClientSHA256: strings.Repeat("b", 64), Daemon: filepath.Join(input.Root, "pueued"), DaemonSHA256: strings.Repeat("c", 64)}, Context: input.Context,
	}
	inputs, err := controlrecord.MarshalCanonical(legacy)
	if err != nil {
		t.Fatal(err)
	}
	historical := struct {
		Protocol     int             `json:"protocol"`
		Sequence     uint64          `json:"sequence"`
		Epoch        string          `json:"epoch"`
		Inputs       json.RawMessage `json:"inputs"`
		InputsSHA256 string          `json:"inputs_sha256"`
		Starter      json.RawMessage `json:"starter"`
		AcceptedAt   string          `json:"accepted_at"`
		Deadline     string          `json:"deadline"`
	}{1, intent.Sequence, intent.Epoch, bytes.TrimSpace(inputs), taskdigest.ComputeSHA256(inputs), json.RawMessage(`{"kind":"outside","root":"/old-root","root_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","pid":7,"start_token":"fixture:7"}`), intent.AcceptedAt, intent.Deadline}
	data, err := controlrecord.MarshalCanonical(historical)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.journal.pin.Root(), "infrastructure", recordpath.IntentName(1))
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	releaseProducerFixtureLease(t, f)
	starts := 0
	attempt, err := producerInvocation(t).establishOutside(t.Context(), f.journal.store, f.request, f.host, producerNative{start: func(*exec.Cmd) error { starts++; return errors.New("unexpected native Start") }})
	ownProducerAttempt(t, attempt)
	if err == nil || task.RecordAbsent(err) || starts != 0 || f.host.calls != 0 {
		t.Fatalf("unreadable accepted history authorized replay: starts=%d prepares=%d error=%v", starts, f.host.calls, err)
	}
	after, readErr := os.ReadFile(path)
	if readErr != nil || !bytes.Equal(after, data) {
		t.Fatalf("historical refusal changed accepted bytes: %v", readErr)
	}
}

func TestUpgradePreflightElectionNeverCreatesMissingOwnerLocks(t *testing.T) {
	for _, name := range []string{instancefile.Name, filepath.Join("infrastructure", ".operation.lock")} {
		t.Run(name, func(t *testing.T) {
			f := producerFixture(t)
			releaseProducerFixtureLease(t, f)
			path := filepath.Join(f.journal.pin.Root(), name)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			before := producerBudgetTree(t, f.journal.pin.Root())
			request := f.request
			request.Initial = infrastartup.InitialOperation{Kind: infrastartup.InitialUpgradePreflight}
			attempt, err := producerInvocation(t).EstablishOutside(t.Context(), f.journal.store, request, f.host)
			ownProducerAttempt(t, attempt)
			if err == nil || !errors.Is(err, os.ErrNotExist) || f.host.calls != 0 {
				t.Fatalf("missing startup lock was repaired: prepare=%d err=%v", f.host.calls, err)
			}
			if !maps.Equal(before, producerBudgetTree(t, f.journal.pin.Root())) {
				t.Fatal("preflight election created or changed files")
			}
		})
	}
}
