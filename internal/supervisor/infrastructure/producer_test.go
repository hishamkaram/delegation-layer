package infrastructure

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contextread"
	ownerargs "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/invocation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// The host below supplies data fixtures only. Native eligibility belongs to
// the fixed app host; no native command is executed in these election tests.
type producerTestHost struct {
	artifacts infrastartup.Artifacts
	calls     int
	prepare   func(context.Context, *taskdir.Store) error
}

func (h *producerTestHost) PrepareOutsideRunner(ctx context.Context, target *taskdir.Store) (string, error) {
	h.calls++
	if h.prepare != nil {
		if err := h.prepare(ctx, target); err != nil {
			return "", err
		}
	}
	return h.artifacts.Runner, nil
}

type producerDataFixture struct {
	journal *intentJournal
	lease   *Lease
	request EstablishmentRequest
	host    *producerTestHost
}

func producerInvocation(t *testing.T) InvocationSource {
	t.Helper()
	source, err := CaptureInvocationSource(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return source
}

func producerFixture(t *testing.T) producerDataFixture {
	t.Helper()
	requireComponentEntryTestHost(t)
	j, lease := journalFixture(t)
	return producerFixtureWithJournal(t, j, lease)
}

func producerFixtureWithJournal(t *testing.T, j *intentJournal, lease *Lease) producerDataFixture {
	t.Helper()
	artifacts := infrastartup.Artifacts{Runner: filepath.Join(j.pin.Root(), "runner")}
	record := contextForJournal(t, j)
	record.OS = runtime.GOOS
	request := EstablishmentRequest{Context: record, Deadline: time.Now().Add(time.Minute)}
	return producerDataFixture{j, lease, request, &producerTestHost{artifacts: artifacts}}
}

func ownProducerAttempt(t *testing.T, attempt *StartupAttempt) {
	t.Helper()
	if attempt != nil {
		t.Cleanup(func() {
			if err := attempt.Close(); err != nil {
				t.Error(err)
			}
		})
	}
}

func seedProducerIntent(t *testing.T, f producerDataFixture, sequence uint64, expired bool) infrastartup.StartupIntent {
	t.Helper()
	intent := producerIntent(t, f, sequence, expired)
	requireJournalPut(t, f.journal, f.lease, intent)
	return intent
}

func producerIntent(t *testing.T, f producerDataFixture, sequence uint64, expired bool) infrastartup.StartupIntent {
	t.Helper()
	intent := journalIntent(t, f.journal, sequence)
	intent.Inputs.Artifacts = f.host.artifacts
	reference, _, err := f.journal.stageContext(t.Context(), f.request.Context)
	if err != nil {
		t.Fatal(err)
	}
	intent.Inputs.Context = reference
	intent.Epoch = taskdigest.ComputeSHA256([]byte(intent.Epoch + string(rune(sequence))))[:32]
	intent.AcceptedAt = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	intent.Deadline = time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)
	if expired {
		intent.Deadline = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	}
	startupfixture.RefreshIntentDigest(t, &intent)
	return intent
}

func releaseProducerFixtureLease(t *testing.T, f producerDataFixture) {
	t.Helper()
	if err := f.lease.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestProducerBusyEquivalentJoinsWithoutPreparation(t *testing.T) {
	f := producerFixture(t)
	intent := seedProducerIntent(t, f, 1, false)
	request := f.request
	// A fresh request never renews the accepted attempt's deadline.
	request.Deadline = time.Now().Add(30 * time.Second)
	attempt, err := producerInvocation(t).EstablishOutside(t.Context(), f.journal.store, request, f.host)
	ownProducerAttempt(t, attempt)
	if err != nil || attempt == nil || attempt.Reference() != startupfixture.SettlementReference(t, intent) || f.host.calls != 0 || attempt.NativeCompletion() != nil {
		t.Fatalf("busy join: host calls=%d err=%v", f.host.calls, err)
	}
	if attempt.intent.Deadline != intent.Deadline {
		t.Fatal("join renewed original startup deadline")
	}
}

func TestProducerFreeFutureIntentJoinsWithoutNewStart(t *testing.T) {
	f := producerFixture(t)
	intent := seedProducerIntent(t, f, 1, false)
	releaseProducerFixtureLease(t, f)
	starts := 0
	attempt, err := producerInvocation(t).establishOutside(t.Context(), f.journal.store, f.request, f.host, producerNative{start: func(*exec.Cmd) error { starts++; return errors.New("unexpected Start") }})
	ownProducerAttempt(t, attempt)
	if err != nil || attempt == nil || attempt.Reference() != startupfixture.SettlementReference(t, intent) || starts != 0 || f.host.calls != 0 {
		t.Fatalf("future join: starts=%d prepare=%d err=%v", starts, f.host.calls, err)
	}
	lease, acquired, err := f.journal.tryAcquire(t.Context())
	if lease != nil {
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}
	if err != nil || !acquired {
		t.Fatalf("passive join retained election: acquired=%t err=%v", acquired, err)
	}
}

func TestProducerBirthUsesCheckedRawScopeNotSelectedConfiguration(t *testing.T) {
	f := producerFixture(t)
	releaseProducerFixtureLease(t, f)
	f.request.Context.ControlEnvironment = []string{"DELEGATION_LAYER_PROCESS_SCOPE=pg:11111111111111111111111111111111", "DELEGATE_INFRASTRUCTURE_ORIGIN=foreign selected context", "SELECTED_ONLY=configuration"}
	original := f.request.Context.Clone()
	raw := os.Environ()
	refused := errors.New("owned native boundary refusal")
	starts := 0
	attempt, err := producerInvocation(t).establishOutside(t.Context(), f.journal.store, f.request, f.host, producerNative{start: func(command *exec.Cmd) error {
		starts++
		if !slices.Equal(command.Env, raw) {
			t.Error("birth used selected control scope instead of checked raw native scope")
		}
		if len(command.ExtraFiles) != 1 || command.SysProcAttr == nil {
			t.Error("birth lost fixed FD3 or independent native session")
		}
		invocation, handled, parseErr := ownerargs.Parse(command.Args[1:])
		if parseErr != nil || !handled || invocation.Root != f.journal.pin.Root() {
			t.Error("birth changed fixed owner argv")
		}
		return refused
	}})
	ownProducerAttempt(t, attempt)
	if !errors.Is(err, refused) || attempt == nil || starts != 1 || attempt.Reference().Sequence != 1 {
		t.Fatalf("birth refusal lost durable acceptance: starts=%d err=%v", starts, err)
	}
	stored, readErr := f.journal.readIntent(t.Context(), 1)
	if readErr != nil {
		t.Fatal(readErr)
	}
	contextRecord, readErr := contextread.Passive(t.Context(), attempt.reader, stored.Inputs.Context)
	if readErr != nil || !slices.Equal(contextRecord.ControlEnvironment, original.ControlEnvironment) {
		t.Fatalf("accepted selected context changed: %v", readErr)
	}
}

func TestProducerRequiresAllPriorSettlementsBeforeSuccessor(t *testing.T) {
	f := producerFixture(t)
	seedProducerIntent(t, f, 1, true)
	seedProducerIntent(t, f, 2, true)
	releaseProducerFixtureLease(t, f)
	starts := 0
	attempt, err := producerInvocation(t).establishOutside(t.Context(), f.journal.store, f.request, f.host, producerNative{start: func(*exec.Cmd) error { starts++; return errors.New("unexpected Start") }})
	ownProducerAttempt(t, attempt)
	if err == nil || starts != 0 || f.host.calls != 0 {
		t.Fatalf("unsettled history allowed successor: starts=%d prepare=%d err=%v", starts, f.host.calls, err)
	}
	if _, readErr := f.journal.readIntent(t.Context(), 3); !task.RecordAbsent(readErr) {
		t.Fatalf("successor created despite unsettled predecessor: %v", readErr)
	}
}

func TestProducerExpiredUnassumedSettlesBeforeNewAcceptance(t *testing.T) {
	f := producerFixture(t)
	old := seedProducerIntent(t, f, 1, true)
	releaseProducerFixtureLease(t, f)
	refusal := errors.New("stop before actual native Start")
	attempt, err := producerInvocation(t).establishOutside(t.Context(), f.journal.store, f.request, f.host, producerNative{start: func(*exec.Cmd) error { return refusal }})
	ownProducerAttempt(t, attempt)
	if !errors.Is(err, refusal) || attempt == nil || attempt.Reference().Sequence != 2 {
		t.Fatalf("expired successor: %v", err)
	}
	record, readErr := f.journal.readSettlement(t.Context(), startupfixture.SettlementReference(t, old))
	if readErr != nil || record.Reason != startupsettlement.UnassumedExpired {
		t.Fatalf("prior attempt not canonically settled: %v", readErr)
	}
}

func TestProducerMismatchAndCancellationRefuseWithoutPreparation(t *testing.T) {
	for _, fault := range []string{"context", "canceled"} {
		t.Run(fault, func(t *testing.T) {
			f := producerFixture(t)
			seedProducerIntent(t, f, 1, false)
			request := f.request
			ctx := t.Context()
			switch fault {
			case "context":
				request.Context.ControlEnvironment = append(slices.Clone(request.Context.ControlEnvironment), "DIFFERENT=context")
			case "canceled":
				canceled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = canceled
			}
			attempt, err := producerInvocation(t).EstablishOutside(ctx, f.journal.store, briefly(request), f.host)
			ownProducerAttempt(t, attempt)
			if err == nil || f.host.calls != 0 {
				t.Fatalf("invalid join prepared target: %v", err)
			}
		})
	}
}

func TestProducerObservedChildUsesNativeIdentitySemantics(t *testing.T) {
	attempt := &StartupAttempt{child: &producerChild{pid: 7, identity: infrastartup.ProcessIdentity{PID: 7, StartToken: "darwin-v2:10:20:77"}}}
	if err := attempt.matchObservedChild(infrastartup.StartupAssumption{Process: infrastartup.ProcessIdentity{PID: 7, StartToken: "darwin-v2:11:21:77"}}); err != nil {
		t.Fatalf("same native uniqueid after exec refused: %v", err)
	}
	for _, identity := range []infrastartup.ProcessIdentity{{PID: 8, StartToken: "darwin-v2:11:21:77"}, {PID: 7, StartToken: "darwin-v2:10:20:78"}, {PID: 7, StartToken: "darwin-v2:10:20:bad"}} {
		if err := attempt.matchObservedChild(infrastartup.StartupAssumption{Process: identity}); err == nil {
			t.Fatal("different or malformed incarnation accepted")
		}
	}
}

func TestProducerBusyTerminalAttemptRefusesJoin(t *testing.T) {
	for _, settled := range []bool{false, true} {
		t.Run(fmt.Sprintf("settled=%t", settled), func(t *testing.T) {
			f := producerFixture(t)
			intent := seedProducerIntent(t, f, 1, true)
			if settled {
				if _, _, err := f.journal.settleStartup(t.Context(), f.lease, startupfixture.SettlementReference(t, intent)); err != nil {
					t.Fatal(err)
				}
			}
			attempt, err := producerInvocation(t).EstablishOutside(t.Context(), f.journal.store, briefly(f.request), f.host)
			ownProducerAttempt(t, attempt)
			if !startcontention.Only(err) || attempt != nil || f.host.calls != 0 {
				t.Fatalf("busy terminal attempt joined: attempt=%t err=%v", attempt != nil, err)
			}
		})
	}
}

func TestProducerObservationExpiredUnassumedRefusesPending(t *testing.T) {
	f := producerFixture(t)
	intent := seedProducerIntent(t, f, 1, true)
	attempt := &StartupAttempt{target: f.journal.store, pin: f.journal.pin, intent: intent}
	var err error
	attempt.reader, err = taskdir.OpenReadOnlyStoreContext(t.Context(), f.journal.pin.Root(), predicate.Default())
	ownProducerAttempt(t, attempt)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if ready, observeErr := attempt.Observe(ctx); !errors.Is(observeErr, context.DeadlineExceeded) || ready {
		t.Fatalf("expired unassumed remained pending: ready=%t err=%v", ready, observeErr)
	}
}

func TestProducerBusyCorruptSettlementPreservesFault(t *testing.T) {
	f := producerFixture(t)
	seedProducerIntent(t, f, 1, false)
	if err := f.journal.control.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		_, putErr := tx.Put(recordpath.SettlementName(1), startupsettlement.Record{Protocol: infraprotocol.RecordProtocolVersion})
		return putErr
	}); err != nil {
		t.Fatal(err)
	}
	attempt, err := producerInvocation(t).EstablishOutside(t.Context(), f.journal.store, f.request, f.host)
	ownProducerAttempt(t, attempt)
	if err == nil || errors.Is(err, task.ErrLockBusy) || attempt != nil || f.host.calls != 0 {
		t.Fatalf("corrupt settlement became clean busy/join: attempt=%t err=%v", attempt != nil, err)
	}
}

func TestProducerExpiredDeadlineRefusesBeforeTargetWrites(t *testing.T) {
	f := producerFixture(t)
	releaseProducerFixtureLease(t, f)
	before := producerBudgetTree(t, f.journal.pin.Root())
	request := f.request
	request.Deadline = time.Now().Add(-time.Nanosecond)
	starts := 0
	attempt, err := producerInvocation(t).establishOutside(t.Context(), f.journal.store, request, f.host, producerNative{start: func(*exec.Cmd) error { starts++; return errors.New("unexpected native Start") }})
	ownProducerAttempt(t, attempt)
	if !errors.Is(err, context.DeadlineExceeded) || attempt != nil || f.host.calls != 0 || starts != 0 {
		t.Fatalf("expired startup deadline accepted: attempt=%t prepare=%d starts=%d err=%v", attempt != nil, f.host.calls, starts, err)
	}
	if !maps.Equal(before, producerBudgetTree(t, f.journal.pin.Root())) {
		t.Fatal("deadline refusal changed target bytes, modes or modification times")
	}
}

type producerBudgetPath struct {
	mode     fs.FileMode
	modified time.Time
	data     string
}

func producerBudgetTree(t *testing.T, root string) map[string]producerBudgetPath {
	t.Helper()
	result := map[string]producerBudgetPath{}
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		record := producerBudgetPath{mode: info.Mode(), modified: info.ModTime()}
		if info.Mode().IsRegular() {
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			record.data = string(data)
		}
		result[path] = record
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return result
}
