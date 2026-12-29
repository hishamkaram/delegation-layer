package guardian

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	guardianrecordfixture "github.com/hishamkaram/delegation-layer/internal/guardian/internal/recordfixture"
	"github.com/hishamkaram/delegation-layer/internal/guardian/internal/scopefixture"
	guardiantimeline "github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/timeline"
	guardianwire "github.com/hishamkaram/delegation-layer/internal/guardian/internal/wire"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestLifetimeGuardianDurableUserStopOwnsNativeTermination(t *testing.T) {
	requested := make(chan struct{})
	observed := make(chan struct{})
	var observedOnce sync.Once
	f := newLifetimeGuardianTestFixtureWithOptions(
		t,
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		nil,
		func(options *guardiansetup.Options) {
			options.StopPoll = time.Millisecond
			options.UserStop = func() (bool, error) {
				select {
				case <-requested:
					observedOnce.Do(func() { close(observed) })
					return true, nil
				default:
					return false, nil
				}
			}
		},
	)
	f.scope.SetEmptyResults([]bool{false, true})
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	if err := f.waitForWorker(t); err != nil {
		t.Fatal(err)
	}
	f.callMust(t, "begin", f.message(guardianwire.Begin, 1, 0))
	f.callMust(t, "started", f.message(guardianwire.Started, 1, 101))
	close(requested)
	select {
	case <-observed:
	case <-time.After(hanglimit.Duration):
		t.Fatal("guardian did not observe the durable user stop request")
	}
	f.worker.Release()
	err := f.waitRun(t)
	if !errors.Is(err, errLifetimeGuardianStopRequested) {
		t.Fatalf("run error = %v, want durable user stop", err)
	}
	causes := f.records.TerminationCauses()
	if len(causes) != 1 || causes[0] != lifetimerecord.LifetimeTerminationRequested {
		t.Fatalf("termination causes = %v, want [%s]", causes, lifetimerecord.LifetimeTerminationRequested)
	}
	_, terminate, _ := f.scope.Counts()
	if terminate != 1 {
		t.Fatalf("native scope terminate calls = %d, want 1", terminate)
	}
}

// A user stop that is visible but could not be proven durable terminates
// nothing; the guardian keeps supervising and acts once the proof succeeds.
func TestLifetimeGuardianKeepsWorkWhileUserStopIsUnproven(t *testing.T) {
	proven := make(chan struct{})
	observed := make(chan struct{})
	var observedOnce sync.Once
	unprovenPolls := make(chan struct{}, 1)
	f := newLifetimeGuardianTestFixtureWithOptions(
		t,
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		nil,
		func(options *guardiansetup.Options) {
			options.StopPoll = time.Millisecond
			options.UserStop = func() (bool, error) {
				select {
				case <-proven:
					observedOnce.Do(func() { close(observed) })
					return true, nil
				default:
				}
				select {
				case unprovenPolls <- struct{}{}:
				default:
				}
				return false, fmt.Errorf("%w: injected stop proof failure", prooferr.ErrUncertainDurability)
			}
		},
	)
	f.scope.SetEmptyResults([]bool{false, true})
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	if err := f.waitForWorker(t); err != nil {
		t.Fatal(err)
	}
	f.callMust(t, "begin", f.message(guardianwire.Begin, 1, 0))
	f.callMust(t, "started", f.message(guardianwire.Started, 1, 101))
	// Three polls: the second and third run only if the first kept serving.
	for range 3 {
		select {
		case <-unprovenPolls:
		case <-time.After(hanglimit.Duration):
			t.Fatal("guardian stopped polling after an unproven user stop")
		}
	}
	if causes := f.records.TerminationCauses(); len(causes) != 0 {
		t.Fatalf("termination causes while the stop is unproven = %v, want none", causes)
	}
	if _, terminate, _ := f.scope.Counts(); terminate != 0 {
		t.Fatalf("native scope terminate calls while the stop is unproven = %d, want 0", terminate)
	}
	close(proven)
	select {
	case <-observed:
	case <-time.After(hanglimit.Duration):
		t.Fatal("guardian did not repeat the proof of the user stop")
	}
	f.worker.Release()
	if err := f.waitRun(t); !errors.Is(err, errLifetimeGuardianStopRequested) {
		t.Fatalf("run error = %v, want the proven user stop", err)
	}
	if causes := f.records.TerminationCauses(); len(causes) != 1 || causes[0] != lifetimerecord.LifetimeTerminationRequested {
		t.Fatalf("termination causes = %v, want [%s]", causes, lifetimerecord.LifetimeTerminationRequested)
	}
}

func TestLifetimeGuardianScenarioDeadlineIsChosenByTheCaller(t *testing.T) {
	before := time.Now()
	deadline := lifetimeGuardianScenarioDeadline(t, lifetimeGuardianScenarioBudget)
	if deadline.After(before.Add(lifetimeGuardianScenarioBudget + time.Minute)) {
		t.Fatalf("scenario deadline %v exceeds the %s budget", deadline, lifetimeGuardianScenarioBudget)
	}
	if testDeadline, bounded := t.Deadline(); bounded && deadline.After(testDeadline.Add(-lifetimeGuardianScenarioReserve)) {
		t.Fatalf("scenario deadline %v leaves less than %s before the test deadline %v", deadline, lifetimeGuardianScenarioReserve, testDeadline)
	}
	// The fixture stores the caller's deadline unchanged, even when it is not
	// the default one.
	chosen := time.Now().Add(3 * time.Minute)
	f := newLifetimeGuardianTestFixtureWithOptionsAndContext(
		t, t.Context(), chosen, nil, lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, nil, nil, nil,
	)
	assertScenarioContextDeadline(t, f, chosen)

	// A bubble caller supplies a fake-clock deadline; the fixture never asks
	// the test binary for a real one.
	synctest.Test(t, func(t *testing.T) {
		fake := time.Now().Add(lifetimeGuardianScenarioBudget)
		f := newLifetimeGuardianTestFixtureWithOptionsAndContext(
			t, t.Context(), fake, nil, lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, nil, nil, nil,
		)
		assertScenarioContextDeadline(t, f, fake)
	})
}

func assertScenarioContextDeadline(t *testing.T, f *lifetimeGuardianTestFixture, want time.Time) {
	t.Helper()
	ctx, cancel := f.scenarioContext(t)
	defer cancel()
	if got, bounded := ctx.Deadline(); !bounded || !got.Equal(want) {
		t.Fatalf("scenario context deadline = %v (bounded %t), want %v", got, bounded, want)
	}
}

func TestLifetimeGuardianStopPollCadencePreservesBudget(t *testing.T) {
	for _, tc := range []struct {
		name       string
		interval   time.Duration
		wantChecks int
	}{
		{"default interval", 0, 0},
		{"explicit interval", 200 * time.Millisecond, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checks := 0
				// The bubble runs on a fake clock, so its scenario deadline comes
				// from that clock rather than from the test binary's deadline.
				f := newLifetimeGuardianTestFixtureWithOptionsAndContext(
					t, t.Context(), time.Now().Add(lifetimeGuardianScenarioBudget),
					nil, lifetimebackend.KindProcessGroup, lifetimebackend.AssuranceCooperative, nil,
					func(scope *scopefixture.Scope) { scope.SetEmptyResults([]bool{false, true}) },
					func(options *guardiansetup.Options) {
						options.Now = time.Now
						options.Deadline = time.Now().Add(350 * time.Millisecond)
						options.StopPoll = tc.interval
						options.UserStop = func() (bool, error) {
							checks++
							return false, nil
						}
					},
				)
				f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
				f.callMust(t, "begin", f.message(guardianwire.Begin, 1, 0))
				f.callMust(t, "started", f.message(guardianwire.Started, 1, 101))
				synctest.Wait()
				// Advance fake time past the budget while the worker remains
				// active; release and join it only after budget recovery runs.
				time.Sleep(450 * time.Millisecond)
				synctest.Wait()
				f.worker.Release()
				err := f.waitRun(t)
				<-f.runExited
				if !errors.Is(err, errLifetimeGuardianDeadline) {
					t.Fatalf("run error = %v, want budget deadline", err)
				}
				if causes := f.records.TerminationCauses(); len(causes) != 1 || causes[0] != lifetimerecord.LifetimeTerminationBudget {
					t.Fatalf("termination causes = %v, want [%s]", causes, lifetimerecord.LifetimeTerminationBudget)
				}
				if checks != tc.wantChecks {
					t.Fatalf("user-stop checks = %d, want %d before the budget deadline", checks, tc.wantChecks)
				}
			})
		})
	}
}

func (f *lifetimeGuardianTestFixture) setNow(now time.Time) {
	f.nowMu.Lock()
	f.now = now
	f.nowMu.Unlock()
}

func (f *lifetimeGuardianTestFixture) message(kind string, sequence uint64, pid int) guardianwire.Message {
	return guardianwire.Message{
		Version:  guardianwire.ProtocolVersion,
		Type:     kind,
		TaskID:   guardianrecordfixture.TaskID,
		Sequence: sequence,
		PID:      pid,
	}
}

// scenarioContext bounds a fixture step by the scenario's one deadline. Calls
// that have no timeout contract use it instead of a per-call budget, which host
// load can expire before the guardian replies.
func (f *lifetimeGuardianTestFixture) scenarioContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithDeadline(t.Context(), f.scenarioDeadline)
}

func (f *lifetimeGuardianTestFixture) call(t *testing.T, message guardianwire.Message) error {
	t.Helper()
	ctx, cancel := f.scenarioContext(t)
	defer cancel()
	return f.client.CallContext(ctx, message)
}

// callRefusedOrClosed sends a message after which the guardian terminates and
// then either replies with a refusal carrying code or closes the control
// stream. The client sees the close as io.EOF while waiting for the reply, or
// as io.ErrClosedPipe when the guardian, which also fences on the deadline by
// itself, closed it before the client wrote. A client-side deadline is none of
// these.
func (f *lifetimeGuardianTestFixture) callRefusedOrClosed(t *testing.T, label string, message guardianwire.Message, code string) {
	t.Helper()
	err := f.call(t, message)
	refused := "task lifetime request refused: " + code
	if err == nil || (err.Error() != refused && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrClosedPipe)) {
		t.Fatalf("%s = %v, want protocol refusal %q or a closed control stream (EOF or closed pipe)", label, err, refused)
	}
}

// callRefused sends a message the guardian must answer with a protocol refusal
// carrying code. A deadline, a closed stream or any other error is not a
// refusal, so a guardian that never replies cannot satisfy it.
func (f *lifetimeGuardianTestFixture) callRefused(t *testing.T, label string, message guardianwire.Message, code string) {
	t.Helper()
	err := f.call(t, message)
	if want := "task lifetime request refused: " + code; err == nil || err.Error() != want {
		t.Fatalf("%s = %v, want protocol refusal %q", label, err, want)
	}
}

func (f *lifetimeGuardianTestFixture) callMust(t *testing.T, label string, message guardianwire.Message) {
	t.Helper()
	if err := f.call(t, message); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
}

func (f *lifetimeGuardianTestFixture) waitRun(t *testing.T) error {
	t.Helper()
	ctx, cancel := f.scenarioContext(t)
	defer cancel()
	select {
	case err := <-f.runDone:
		return err
	case <-ctx.Done():
		t.Fatalf("guardian did not finish: %v", ctx.Err())
		return ctx.Err()
	}
}

func TestLifetimeGuardianNormalClose(t *testing.T) {
	f := newLifetimeGuardianTestFixture(t)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callMust(t, "begin", f.message(guardianwire.Begin, 1, 0))
	f.callMust(t, "started", f.message(guardianwire.Started, 1, 101))
	f.callMust(t, "finish", f.message(guardianwire.Finish, 1, 0))
	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run: %v", err)
	}

	causes := f.records.TerminationCauses()
	if len(causes) != 1 || causes[0] != lifetimerecord.LifetimeTerminationCompleted {
		t.Fatalf("termination causes = %v, want [%s]", causes, lifetimerecord.LifetimeTerminationCompleted)
	}
	launch := f.records.LaunchFacts()
	if launch.Sequence != 1 || launch.PID != 101 {
		t.Fatalf("launch = %+v", launch)
	}
	empty, terminate, closeCalls := f.scope.Counts()
	if empty != 2 || terminate != 0 || closeCalls != 1 {
		t.Fatalf("scope calls = empty %d terminate %d close %d", empty, terminate, closeCalls)
	}
	start, wait := f.worker.Counts()
	if start != 1 || wait != 1 {
		t.Fatalf("worker calls = start %d wait %d, want 1/1", start, wait)
	}
	events := f.timeline.Snapshot()
	guardiantimeline.AssertContains(t, events, "acquire", "intent", "scope", "scope-bind-owner", "registration", "worker-start", "scope-track-worker", "worker-wait", "worker-record", "termination-record", "worker-wait-record", "scope-destroy", "scope-release", "release")
	guardiantimeline.AssertOrder(t, events, "acquire", "intent", "scope", "scope-bind-owner", "registration", "worker-start", "scope-track-worker", "worker-record", "termination-record", "worker-wait-record", "scope-destroy", "scope-release", "release")
}

type lifetimeTestContextKey struct{}

func TestLifetimeGuardianRecordBoundariesPreserveSelectedContext(t *testing.T) {
	marker := &struct{}{}
	runContext := context.WithValue(t.Context(), lifetimeTestContextKey{}, marker)
	f := newLifetimeGuardianTestFixtureWithOptionsAndContext(
		t,
		runContext,
		lifetimeGuardianScenarioDeadline(t, lifetimeGuardianScenarioBudget),
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		nil,
		nil,
	)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callMust(t, "begin", f.message(guardianwire.Begin, 1, 0))
	f.callMust(t, "started", f.message(guardianwire.Started, 1, 101))
	f.callMust(t, "finish", f.message(guardianwire.Finish, 1, 0))
	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run: %v", err)
	}

	intentContext, registrationContext, workerContext, workerWaitContext := f.records.BoundaryWriteContexts()
	for name, ctx := range map[string]context.Context{
		"intent":       intentContext,
		"registration": registrationContext,
		"worker":       workerContext,
		"worker Wait":  workerWaitContext,
	} {
		if ctx == nil {
			t.Fatalf("%s record received nil context", name)
		}
		if got := ctx.Value(lifetimeTestContextKey{}); got != marker {
			t.Fatalf("%s record lost caller context value: %v", name, got)
		}
	}
	for name, ctx := range map[string]context.Context{"intent": intentContext, "registration": registrationContext} {
		if deadline, bounded := ctx.Deadline(); !bounded || !deadline.Equal(f.guardian.options.Deadline) {
			t.Fatalf("%s record context deadline = %v bounded=%t, want the immutable startup deadline %v", name, deadline, bounded, f.guardian.options.Deadline)
		}
	}
	if workerContext.Done() != nil {
		t.Fatal("worker identity record did not retain its non-cancelable ownership context")
	}
}

func TestLifetimeGuardianTerminationUsesSameContextForAmbiguousReplay(t *testing.T) {
	marker := &struct{}{}
	runContext := context.WithValue(t.Context(), lifetimeTestContextKey{}, marker)
	wantErr := errors.New("ambiguous termination write")
	f := newLifetimeGuardianTestFixtureWithOptionsAndContext(
		t,
		runContext,
		lifetimeGuardianScenarioDeadline(t, lifetimeGuardianScenarioBudget),
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		nil,
		func(options *guardiansetup.Options) {
			records := lifetimeGuardianTestRecordsFromOptions(t, options)
			records.Configure(func(script *guardianrecordfixture.Script) {
				script.TerminationErrors = []error{wantErr}
				script.TerminationCommitOnError = true
			})
		},
	)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	f.callMust(t, "close", f.message(guardianwire.Close, 0, 0))
	f.worker.Release()
	if err := f.waitRun(t); err != nil {
		t.Fatalf("run after ambiguous termination write: %v", err)
	}

	recordContexts, _ := f.records.TerminationContexts()
	if len(recordContexts) != 2 {
		t.Fatalf("termination writes = %d, want the original write and one exact replay", len(recordContexts))
	}
	recordContext := recordContexts[0]
	if recordContexts[1] != recordContext {
		t.Fatal("ambiguity replay did not use the exact state-machine termination context")
	}
	if recordContext.Value(lifetimeTestContextKey{}) != marker {
		t.Fatal("termination context lost the caller context value")
	}
}

func TestLifetimeGuardianRecordTerminationHandlesNilAndCanceledContext(t *testing.T) {
	records := guardianrecordfixture.New(guardianrecordfixture.Script{Timeline: &guardiantimeline.Timeline{}})
	guardian := &Guardian{options: guardiansetup.Options{Records: records}}
	var nilContext context.Context
	if err := guardian.recordTermination(nilContext); !errors.Is(err, context.Canceled) {
		t.Fatalf("nil termination context error = %v, want context canceled", err)
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := guardian.recordTermination(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled termination context error = %v, want context canceled", err)
	}
	if got := len(records.TerminationCauses()); got != 0 {
		t.Fatalf("canceled termination published %d records, want 0", got)
	}
}

func TestLifetimeGuardianExpiredRecoveryReadsUseCallerContext(t *testing.T) {
	marker := &struct{}{}
	runContext := context.WithValue(t.Context(), lifetimeTestContextKey{}, marker)
	records := guardianrecordfixture.New(guardianrecordfixture.Script{Timeline: &guardiantimeline.Timeline{}})
	guardian := &Guardian{options: guardiansetup.Options{
		Records: records,
		ReconcileOwned: func(context.Context) error {
			return nil
		},
	}}
	if err := guardian.replay().RecoverExpired(runContext, errLifetimeGuardianDeadline); !errors.Is(err, errLifetimeGuardianDeadline) {
		t.Fatalf("expired recovery error = %v, want deadline", err)
	}

	intentContext, registrationContext := records.BoundaryReadContexts()
	if intentContext == nil || registrationContext == nil {
		t.Fatalf("expired recovery read contexts = intent %v, registration %v; want both present", intentContext, registrationContext)
	}
	if intentContext != runContext || registrationContext != runContext {
		t.Fatal("expired recovery reads did not receive the state-machine context")
	}
	if intentContext.Value(lifetimeTestContextKey{}) != marker || registrationContext.Value(lifetimeTestContextKey{}) != marker {
		t.Fatal("expired recovery reads lost the caller context value")
	}
}

func TestLifetimeGuardianCancellationStillFinalizesResidentScope(t *testing.T) {
	runContext, cancel := context.WithCancel(t.Context())
	f := newLifetimeGuardianTestFixtureWithOptionsAndContext(
		t,
		runContext,
		lifetimeGuardianScenarioDeadline(t, lifetimeGuardianScenarioBudget),
		nil,
		lifetimebackend.KindProcessGroup,
		lifetimebackend.AssuranceCooperative,
		nil,
		nil,
		nil,
	)
	f.callMust(t, "hello", f.message(guardianwire.Hello, 0, 0))
	cancel()
	f.worker.Release()
	if err := f.waitRun(t); err == nil {
		t.Fatal("Run returned nil after canceled serve context")
	}
	if causes := f.records.TerminationCauses(); len(causes) != 1 || causes[0] != lifetimerecord.LifetimeTerminationRecovery {
		t.Fatalf("termination causes = %v, want recovery termination", causes)
	}
	if waits := f.records.RecordedWorkerWaits(); len(waits) != 1 {
		t.Fatalf("worker Wait records = %d, want exact Wait before release", len(waits))
	}
	if destroy, release := f.scope.DisposalCounts(); destroy != 1 || release != 1 {
		t.Fatalf("canceled cleanup disposal = destroy %d release %d, want 1/1", destroy, release)
	}
	guardiantimeline.AssertOrder(t, f.timeline.Snapshot(), "termination-record", "worker-wait-record", "scope-destroy", "scope-release", "release")
}
