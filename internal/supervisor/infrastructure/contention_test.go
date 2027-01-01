package infrastructure

import (
	"context"
	"errors"
	"maps"
	"os/exec"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// A refusal that does not wait arrives well within this time.
const contentionObservation = 500 * time.Millisecond

// briefly shortens the time limit of a command that will wait until it ends.
func briefly(request EstablishmentRequest) EstablishmentRequest {
	request.Deadline = time.Now().Add(2 * time.Second)
	return request
}

type contendedResult struct {
	attempt *StartupAttempt
	err     error
}

// contendedCommand is another command of the same root, with its own store.
type contendedCommand struct {
	host   *producerTestHost
	cancel context.CancelFunc
	result chan contendedResult
}

// contend runs the second command while another one holds the owner lock.
func contend(t *testing.T, root string, request EstablishmentRequest, host *producerTestHost, native producerNative) contendedCommand {
	t.Helper()
	store, err := taskdir.OpenStoreWithPredicatesContext(t.Context(), root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	command := contendedCommand{host: host, cancel: cancel, result: make(chan contendedResult, 1)}
	source := producerInvocation(t)
	finished := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		<-finished
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	go func() {
		defer close(finished)
		attempt, establishErr := source.establishOutside(ctx, store, request, host, native)
		command.result <- contendedResult{attempt, establishErr}
	}()
	return command
}

func (c contendedCommand) requireWaiting(t *testing.T) {
	t.Helper()
	select {
	case result := <-c.result:
		t.Fatalf("command did not wait for the start in progress: attempt=%t err=%v", result.attempt != nil, result.err)
	case <-time.After(contentionObservation):
	}
}

func (c contendedCommand) wait(t *testing.T) contendedResult {
	t.Helper()
	select {
	case result := <-c.result:
		return result
	case <-time.After(hanglimit.Duration):
		t.Fatal("waiting command did not finish")
		return contendedResult{}
	}
}

// startingOwner is the first command, stopped after it took the owner lock and
// before it wrote its startup record.
type startingOwner struct {
	fixture *producerNativeFixture
	proceed chan error
	command contendedCommand
}

func startOwnerPausedBeforeRecord(t *testing.T, f *producerNativeFixture, native producerNative) startingOwner {
	t.Helper()
	locked, proceed := make(chan struct{}), make(chan error, 1)
	f.host.prepare = func(ctx context.Context, _ *taskdir.Store) error {
		close(locked)
		select {
		case err := <-proceed:
			return err
		case <-ctx.Done(): // a failed test must not leave this command behind
			return ctx.Err()
		}
	}
	owner := startingOwner{fixture: f, proceed: proceed, command: contend(t, f.store.Root, f.request, f.host, native)}
	select {
	case <-locked:
	case result := <-owner.command.result:
		t.Fatalf("first command finished before its record: %v", result.err)
	case <-time.After(hanglimit.Duration):
		t.Fatal("first command never took the owner lock")
	}
	return owner
}

// countStarts replaces the native start, which the test expects never to run.
func countStarts(starts *int) producerNative {
	return producerNative{start: func(*exec.Cmd) error { *starts++; return errors.New("unexpected Start") }}
}

func TestContendedStartWaitsForTheOtherCommand(t *testing.T) {
	for _, test := range []struct {
		name        string
		predecessor func(*testing.T, *producerNativeFixture)
		environment []string
		sequence    uint64
	}{
		{name: "new root", sequence: 1},
		{name: "settled predecessor", predecessor: seedSettledPredecessor, sequence: 2},
		{name: "predecessor of an earlier boot", predecessor: seedEarlierBootPredecessor, sequence: 2},
		{name: "different environment", environment: []string{"PATH=/another/command"}, sequence: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newProducerNativeFixture(t)
			if test.predecessor != nil {
				test.predecessor(t, f)
			}
			first := startOwnerPausedBeforeRecord(t, f, f.native(t, nil))
			request := f.request
			if test.environment != nil {
				request.Context.ControlEnvironment = test.environment
			}
			starts := 0
			second := contend(t, f.store.Root, request, &producerTestHost{artifacts: f.host.artifacts}, countStarts(&starts))
			second.requireWaiting(t)
			first.proceed <- nil
			started := first.command.wait(t)
			if started.attempt != nil {
				f.attempts = append(f.attempts, started.attempt)
			}
			if started.err != nil || started.attempt == nil || started.attempt.Reference().Sequence != test.sequence {
				t.Fatalf("first command did not start the owner: %v", started.err)
			}
			f.ready(t, started.attempt)
			requireSameOwner(t, second.wait(t), started.attempt.Reference())
			if starts != 0 || second.host.calls != 0 {
				t.Fatalf("waiting command prepared its own start: starts=%d prepared=%d", starts, second.host.calls)
			}
			requireLatestStartup(t, started.attempt, test.sequence)
		})
	}
}

// requireSameOwner accepts both ways to reach the other command's owner: its
// unpublished start is joined, its published owner is contacted.
func requireSameOwner(t *testing.T, result contendedResult, reference infrastartup.StartupReference) {
	t.Helper()
	ownProducerAttempt(t, result.attempt)
	var contact *OwnerContactRequiredError
	switch {
	case result.err == nil && result.attempt != nil:
		if result.attempt.Reference() != reference || result.attempt.NativeCompletion() != nil {
			t.Fatalf("joined another start: %+v", result.attempt.Reference())
		}
	case errors.As(result.err, &contact) && result.attempt == nil:
		if contact.Startup != reference {
			t.Fatalf("contacted another owner: %+v", contact.Startup)
		}
	default:
		t.Fatalf("waiting command was refused: %v", result.err)
	}
}

func requireLatestStartup(t *testing.T, attempt *StartupAttempt, sequence uint64) {
	t.Helper()
	latest, found, err := attempt.journal.latestIntent(t.Context())
	if err != nil || !found || latest.Sequence != sequence {
		t.Fatalf("unexpected number of starts: latest=%d found=%t err=%v", latest.Sequence, found, err)
	}
}

func seedSettledPredecessor(t *testing.T, f *producerNativeFixture) {
	t.Helper()
	journal, lease := journalFixtureWithStore(t, f.store)
	intent := settlementIntent(t, journal, true)
	requireJournalPut(t, journal, lease, intent)
	if _, _, err := journal.settleStartup(t.Context(), lease, startupfixture.SettlementReference(t, intent)); err != nil {
		t.Fatal(err)
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
}

func seedEarlierBootPredecessor(t *testing.T, f *producerNativeFixture) {
	t.Helper()
	journal, lease := journalFixtureWithStore(t, f.store)
	intent := settlementIntent(t, journal, true)
	intent.Inputs.BootID = startupfixture.OtherStableBoot(t, journal.bootID)
	putUncheckedIntent(t, journal, intent)
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
}

// putUncheckedIntent stores an intent the journal would not accept as current.
func putUncheckedIntent(t *testing.T, journal *intentJournal, intent infrastartup.StartupIntent) {
	t.Helper()
	startupfixture.RefreshIntentDigest(t, &intent)
	if err := journal.control.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		_, err := tx.Put(recordpath.IntentName(intent.Sequence), intent)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestContendedStartTakesOverAfterTheOtherCommandFails(t *testing.T) {
	f := newProducerNativeFixture(t)
	abandoned := 0
	first := startOwnerPausedBeforeRecord(t, f, countStarts(&abandoned))
	host := &producerTestHost{artifacts: f.host.artifacts}
	second := contend(t, f.store.Root, f.request, host, f.native(t, nil))
	second.requireWaiting(t)
	refusal := errors.New("first command failed before its record")
	first.proceed <- refusal
	if failed := first.command.wait(t); !errors.Is(failed.err, refusal) || failed.attempt != nil {
		t.Fatalf("first command outcome: attempt=%t err=%v", failed.attempt != nil, failed.err)
	}
	started := second.wait(t)
	if started.attempt != nil {
		f.attempts = append(f.attempts, started.attempt)
	}
	if started.err != nil || started.attempt == nil || started.attempt.Reference().Sequence != 1 || host.calls != 1 || abandoned != 0 {
		t.Fatalf("waiting command did not take over: prepared=%d abandoned starts=%d err=%v", host.calls, abandoned, started.err)
	}
	f.ready(t, started.attempt)
}

// Right after a reboot the newest record is the old one, until the command that
// holds the lock settles it.
func TestContendedStartEndsBeforeTheTimeLimit(t *testing.T) {
	for name, seed := range map[string]func(*testing.T, producerDataFixture){
		"no record yet": func(*testing.T, producerDataFixture) {},
		"record of an earlier boot": func(t *testing.T, f producerDataFixture) {
			intent := settlementIntent(t, f.journal, true)
			intent.Inputs.BootID = startupfixture.OtherStableBoot(t, f.journal.bootID)
			putUncheckedIntent(t, f.journal, intent)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := producerFixture(t)
			seed(t, f)
			request := f.request
			request.Deadline = time.Now().Add(contendedStartReserve + contentionObservation)
			before := producerBudgetTree(t, f.journal.pin.Root())
			starts := 0
			began := time.Now()
			attempt, err := producerInvocation(t).establishOutside(t.Context(), f.journal.store, request, f.host, countStarts(&starts))
			ownProducerAttempt(t, attempt)
			if attempt != nil || !startcontention.Only(err) || errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("time limit did not name the start in progress: attempt=%t err=%v", attempt != nil, err)
			}
			if elapsed := time.Since(began); elapsed < contendedStartInterval || !time.Now().Before(request.Deadline) {
				t.Fatalf("wait ended outside its time: %s", elapsed)
			}
			if starts != 0 || f.host.calls != 0 || !maps.Equal(before, producerBudgetTree(t, f.journal.pin.Root())) {
				t.Fatalf("waiting changed the root or prepared a start: starts=%d prepared=%d", starts, f.host.calls)
			}
		})
	}
}

// joinPendingStart joins the recorded start of another command and waits for its
// owner, like every caller of an establishment.
func joinPendingStart(t *testing.T, f producerDataFixture, request EstablishmentRequest) (time.Duration, error) {
	t.Helper()
	starts := 0
	began := time.Now()
	attempt, err := producerInvocation(t).establishOutside(t.Context(), f.journal.store, request, f.host, countStarts(&starts))
	ownProducerAttempt(t, attempt)
	if err != nil || attempt == nil {
		t.Fatalf("recorded start was not joined: %v", err)
	}
	ctx, cancel := context.WithDeadline(t.Context(), request.Deadline)
	defer cancel()
	err = attempt.WaitForContact(ctx)
	if starts != 0 || f.host.calls != 0 {
		t.Fatalf("joined command prepared its own start: starts=%d prepared=%d", starts, f.host.calls)
	}
	return time.Since(began), err
}

// A joined start that gets no owner in time is still the start of another
// command, whichever of the two time limits ends first.
func TestContendedStartNamesAJoinedStartWithoutAnOwner(t *testing.T) {
	const short, long = contendedStartReserve + contentionObservation, 30 * time.Second
	for _, test := range []struct {
		name            string
		command, record time.Duration
		assumed         bool
	}{
		{name: "command limit", command: short, record: long},
		{name: "command limit with an owner that is not ready", command: short, record: long, assumed: true},
		{name: "record limit", command: long, record: time.Second},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := producerFixture(t)
			intent := producerIntent(t, f, 1, false)
			intent.Deadline = time.Now().Add(test.record).UTC().Format(time.RFC3339Nano)
			requireJournalPut(t, f.journal, f.lease, intent)
			if test.assumed {
				assumption, _ := evidenceForIntent(t, intent)
				if _, err := f.journal.putAssumption(t.Context(), f.lease, assumption); err != nil {
					t.Fatal(err)
				}
			}
			request := f.request
			request.Deadline = time.Now().Add(test.command)
			before := producerBudgetTree(t, f.journal.pin.Root())
			elapsed, err := joinPendingStart(t, f, request)
			if !startcontention.Only(err) || errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("time limit did not name the start in progress: %v", err)
			}
			if limit := min(test.command, test.record+contendedStartReserve); elapsed >= limit {
				t.Fatalf("wait ended after %s, too late for its answer", elapsed)
			}
			if !maps.Equal(before, producerBudgetTree(t, f.journal.pin.Root())) {
				t.Fatal("waiting changed the root")
			}
		})
	}
}

// Nobody holds the lock of a dead starter, so nothing is in progress. A restart
// reports its own attempt instead of another command's.
func TestContendedStartDoesNotNameOtherPendingStarts(t *testing.T) {
	for name, seed := range map[string]func(*testing.T, producerDataFixture, *EstablishmentRequest){
		"dead starter": func(t *testing.T, f producerDataFixture, _ *EstablishmentRequest) {
			seedProducerIntent(t, f, 1, false)
			releaseProducerFixtureLease(t, f)
		},
		"same restart": func(t *testing.T, f producerDataFixture, request *EstablishmentRequest) {
			reference := startupfixture.SettlementReference(t, seedProducerIntent(t, f, 1, true))
			if _, _, err := f.journal.settleStartup(t.Context(), f.lease, reference); err != nil {
				t.Fatal(err)
			}
			request.Initial = infrastartup.InitialOperation{Kind: infrastartup.InitialRuntimeRestart, RestartFrom: reference}
			intent := producerIntent(t, f, 2, false)
			intent.Inputs.Initial, intent.Inputs.RuntimeProducer = request.Initial, infrastartup.ProducerOutside
			startupfixture.RefreshIntentDigest(t, &intent)
			requireJournalPut(t, f.journal, f.lease, intent)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := producerFixture(t)
			request := f.request
			seed(t, f, &request)
			request.Deadline = time.Now().Add(contentionObservation)
			if _, err := joinPendingStart(t, f, request); !errors.Is(err, context.DeadlineExceeded) || startcontention.Only(err) {
				t.Fatalf("pending start was reported as another command's: %v", err)
			}
		})
	}
}

// An owner that is ready when the wait ends is used, not reported as missing.
func TestContendedStartUsesAnOwnerThatIsReadyAtTheEnd(t *testing.T) {
	f := newProducerNativeFixture(t)
	attempt, err := producerInvocation(t).establishOutside(t.Context(), f.store, f.request, f.host, f.native(t, nil))
	if attempt != nil {
		f.attempts = append(f.attempts, attempt)
	}
	if err != nil {
		t.Fatal(err)
	}
	f.ready(t, attempt)
	attempt.occupied, attempt.contendedEnd = true, time.Now().Add(-time.Second)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if err = attempt.WaitForContact(ctx); err != nil {
		t.Fatalf("ready owner was missed: %v", err)
	}
}

// The default limit is 85 s and a connector's is 30 s. The earlier of the two
// limits of a command counts.
func TestContendedStartKeepsTimeForItsAnswer(t *testing.T) {
	now := time.Now()
	for _, test := range []struct{ context, request, end time.Duration }{
		{context: 85 * time.Second, request: 85 * time.Second, end: 83 * time.Second},
		{context: 30 * time.Second, request: 30 * time.Second, end: 28 * time.Second},
		{context: 30 * time.Second, request: 85 * time.Second, end: 28 * time.Second},
		{context: 85 * time.Second, request: 30 * time.Second, end: 28 * time.Second},
		{context: 5 * time.Second, request: 5 * time.Second, end: 4 * time.Second},
	} {
		ctx, cancel := context.WithDeadline(t.Context(), now.Add(test.context))
		if got := contendedStartEnd(ctx, now.Add(test.request), now).Sub(now); got != test.end {
			t.Errorf("limits %s and %s: wait ends after %s, want %s", test.context, test.request, got, test.end)
		}
		cancel()
	}
}

func TestContendedStartCancellationEndsTheWait(t *testing.T) {
	f := producerFixture(t)
	starts := 0
	command := contend(t, f.journal.pin.Root(), f.request, f.host, countStarts(&starts))
	command.requireWaiting(t)
	command.cancel()
	began := time.Now()
	result := command.wait(t)
	ownProducerAttempt(t, result.attempt)
	if !errors.Is(result.err, context.Canceled) || result.attempt != nil || starts != 0 || f.host.calls != 0 {
		t.Fatalf("cancelled wait: attempt=%t starts=%d err=%v", result.attempt != nil, starts, result.err)
	}
	if elapsed := time.Since(began); elapsed > contendedStartReserve {
		t.Fatalf("cancellation was not prompt: %s", elapsed)
	}
}

// A record that does not belong to this root, or whose boot cannot be told, is
// no sign of a start in progress. Only a known earlier boot is.
func TestContendedStartRefusesForeignRecordsAtOnce(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *infrastartup.StartupIntent){
		"foreign root": func(_ *testing.T, i *infrastartup.StartupIntent) { i.Inputs.Root += "-other" },
		"foreign root identifier": func(_ *testing.T, i *infrastartup.StartupIntent) {
			i.Inputs.RootID = "00000000000000000000000000000331"
		},
		"replaced root directory": func(_ *testing.T, i *infrastartup.StartupIntent) { i.Inputs.RootInode++ },
		"foreign root of an earlier boot": func(t *testing.T, i *infrastartup.StartupIntent) {
			i.Inputs.Root += "-other"
			i.Inputs.BootID = startupfixture.OtherStableBoot(t, i.Inputs.BootID)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := producerFixture(t)
			intent := settlementIntent(t, f.journal, true)
			change(t, &intent)
			putUncheckedIntent(t, f.journal, intent)
			starts := 0
			began := time.Now()
			attempt, err := producerInvocation(t).establishOutside(t.Context(), f.journal.store, f.request, f.host, countStarts(&starts))
			ownProducerAttempt(t, attempt)
			if !errors.Is(err, infraorigin.ErrIdentity) || errors.Is(err, task.ErrLockBusy) || attempt != nil || starts != 0 || f.host.calls != 0 {
				t.Fatalf("foreign record was not refused: attempt=%t starts=%d err=%v", attempt != nil, starts, err)
			}
			if elapsed := time.Since(began); elapsed > 10*time.Second {
				t.Fatalf("foreign record was waited for: %s", elapsed)
			}
		})
	}
}

// A command that wrote its own startup record follows that attempt, whatever
// the failure looks like.
func TestContendedStartNeverRepeatsItsOwnStart(t *testing.T) {
	f := producerFixture(t)
	releaseProducerFixtureLease(t, f)
	starts := 0
	attempt, err := producerInvocation(t).establishOutside(t.Context(), f.journal.store, f.request, f.host, producerNative{start: func(*exec.Cmd) error {
		starts++
		return startcontention.InProgress(task.ErrLockBusy)
	}})
	ownProducerAttempt(t, attempt)
	if err == nil || attempt == nil || attempt.Reference().Sequence != 1 || starts != 1 || f.host.calls != 1 {
		t.Fatalf("own start was repeated: starts=%d prepared=%d err=%v", starts, f.host.calls, err)
	}
}

// A free lock beside an unexpired record means that its starter died. Another
// start cannot begin before the record expires, which no wait here shortens.
func TestContendedStartDoesNotWaitForADeadStarter(t *testing.T) {
	f := producerFixture(t)
	seedProducerIntent(t, f, 1, false)
	releaseProducerFixtureLease(t, f)
	request := f.request
	request.Context.ControlEnvironment = []string{"PATH=/another/command"}
	starts := 0
	began := time.Now()
	attempt, err := producerInvocation(t).establishOutside(t.Context(), f.journal.store, request, f.host, countStarts(&starts))
	ownProducerAttempt(t, attempt)
	if !errors.Is(err, task.ErrLockBusy) || startcontention.Only(err) || attempt != nil || starts != 0 || f.host.calls != 0 {
		t.Fatalf("dead starter was reported as a start in progress: attempt=%t starts=%d err=%v", attempt != nil, starts, err)
	}
	if elapsed := time.Since(began); elapsed > 10*time.Second {
		t.Fatalf("command waited for a dead starter: %s", elapsed)
	}
}

// A restart that waited would meet an owner other than its own successor.
func TestContendedRuntimeRestartTriesOnce(t *testing.T) {
	f := producerFixture(t)
	intent := seedProducerIntent(t, f, 1, true)
	reference := startupfixture.SettlementReference(t, intent)
	if _, _, err := f.journal.settleStartup(t.Context(), f.lease, reference); err != nil {
		t.Fatal(err)
	}
	request := f.request
	request.Initial = infrastartup.InitialOperation{Kind: infrastartup.InitialRuntimeRestart, RestartFrom: reference}
	starts := 0
	began := time.Now()
	attempt, err := producerInvocation(t).establishOutside(t.Context(), f.journal.store, request, f.host, countStarts(&starts))
	ownProducerAttempt(t, attempt)
	if !startcontention.Only(err) || attempt != nil || starts != 0 || f.host.calls != 0 {
		t.Fatalf("contended restart: attempt=%t starts=%d err=%v", attempt != nil, starts, err)
	}
	if elapsed := time.Since(began); elapsed > 10*time.Second {
		t.Fatalf("restart waited for the other command: %s", elapsed)
	}
}

// ensure-owner on an existing root starts with an upgrade preflight and waits
// like any other command.
func TestContendedUpgradePreflightWaits(t *testing.T) {
	f := producerFixture(t)
	intent := seedProducerIntent(t, f, 1, true)
	if _, _, err := f.journal.settleStartup(t.Context(), f.lease, startupfixture.SettlementReference(t, intent)); err != nil {
		t.Fatal(err)
	}
	request := f.request
	request.Initial = infrastartup.InitialOperation{Kind: infrastartup.InitialUpgradePreflight}
	starts := 0
	command := contend(t, f.journal.pin.Root(), request, f.host, countStarts(&starts))
	command.requireWaiting(t)
	command.cancel()
	if result := command.wait(t); !errors.Is(result.err, context.Canceled) || result.attempt != nil || starts != 0 {
		t.Fatalf("waiting preflight: attempt=%t starts=%d err=%v", result.attempt != nil, starts, result.err)
	}
}
