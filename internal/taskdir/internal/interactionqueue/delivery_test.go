package interactionqueue_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"

	"golang.org/x/sys/unix"
)

func TestInteractionInboxRetryNeverRedelivers(t *testing.T) {
	store, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	message := taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "Examine latency"}
	receipt, err := td.SubmitInteraction(message)
	testassert.Must(t, err)
	if receipt.State != "queued" {
		t.Fatalf("receipt: %+v", receipt)
	}
	next, err := td.NextInteraction()
	testassert.Must(t, err)
	if next == nil || next.ID != message.ID || next.TurnID != "turn-1" {
		t.Fatalf("wrong delivery: %+v", next)
	}
	// Simulate a crash at the ambiguity boundary: no sent or acknowledged record.
	observer, err := store.OpenTask(td.TaskID)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, observer.Close()) })
	receipt, err = observer.SubmitInteraction(message)
	testassert.Must(t, err)
	if receipt.State != "unknown" {
		t.Fatalf("invented delivery certainty: %+v", receipt)
	}
	next, err = td.NextInteraction()
	testassert.Must(t, err)
	if next != nil {
		t.Fatal("ambiguous delivery replayed")
	}
	message.Text = "Changed payload"
	if _, err = observer.SubmitInteraction(message); !errors.Is(err, taskinteraction.ErrInteractionConflict) {
		t.Fatalf("changed replay: %v", err)
	}
}

// A repeat of a message must not call it queued when nobody will deliver it.
// The previous release left such messages as they were.
func TestRepeatAfterTheRunnerDiedAgreesWithTheEndedState(t *testing.T) {
	for name, test := range map[string]struct {
		start func(*testing.T, time.Duration) (*taskdir.Store, *taskdir.TaskDir)
		want  string
	}{"current": {interactionfixture.Start, "rejected"}, "previous": {interactionfixture.StartPrevious, "queued"}} {
		t.Run(name, func(t *testing.T) {
			store, td := test.start(t, interactionfixture.DefaultBudget)
			message := taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "Examine latency"}
			_, err := td.SubmitInteraction(message)
			testassert.Must(t, err)
			observer, err := store.OpenTask(td.TaskID)
			testassert.Must(t, err)
			t.Cleanup(func() { testassert.Must(t, observer.Close()) })
			testassert.Must(t, td.Close())
			receipt, err := observer.SubmitInteraction(message)
			testassert.Must(t, err)
			state, err := observer.InteractionState()
			testassert.Must(t, err)
			if receipt.State != test.want || !state.Closed || !slices.Equal(state.Deliveries, []taskinteraction.InteractionDelivery{receipt}) {
				t.Fatalf("receipt %+v, state %+v", receipt, state)
			}
		})
	}
}

// The runner's inbox lock proves that it reads messages. Records about how the
// task could end must not stop a delivery. An older runner holds no such lock,
// so there another command that cannot read them adds nothing.
func TestARunnerDeliversWithoutReadingItsLifetimeRecords(t *testing.T) {
	for name, test := range map[string]struct {
		start    func(*testing.T, time.Duration) (*taskdir.Store, *taskdir.TaskDir)
		accepted bool
	}{"current": {interactionfixture.Start, true}, "previous": {interactionfixture.StartPrevious, false}} {
		t.Run(name, func(t *testing.T) {
			store, td := test.start(t, interactionfixture.DefaultBudget)
			message := taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "Examine latency"}
			_, err := td.SubmitInteraction(message)
			testassert.Must(t, err)
			observer := observe(t, store, td)
			second := message
			second.ID = strings.Repeat("c", 32)
			receipt, err := observer.SubmitInteraction(second)
			testassert.Must(t, err)
			if receipt.State != "queued" {
				t.Fatalf("a living runner took no message: %+v", receipt)
			}
			unreadable := filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.RegistrationName)
			testassert.Must(t, os.MkdirAll(unreadable, 0o700))
			next, err := td.NextInteraction()
			testassert.Must(t, err)
			if next == nil || next.ID != message.ID {
				t.Fatalf("wrong delivery: %+v", next)
			}
			_, err = td.InteractionState()
			testassert.Must(t, err)
			receipt, err = observer.SubmitInteraction(message)
			testassert.Must(t, err)
			if receipt.State != "unknown" {
				t.Fatalf("invented delivery certainty: %+v", receipt)
			}
			message.ID = strings.Repeat("b", 32)
			if receipt, err = observer.SubmitInteraction(message); (err == nil) != test.accepted {
				t.Fatalf("receipt %+v, %v", receipt, err)
			}
		})
	}
}

func observe(t *testing.T, store *taskdir.Store, td *taskdir.TaskDir) *taskdir.TaskDir {
	t.Helper()
	observer, err := store.OpenTask(td.TaskID)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, observer.Close()) })
	return observer
}

// Maintenance holds the same locks as a runner. A look at that moment must not
// revive a runner that died before anyone recorded its end.
func TestALostRunnerStaysLostWhileOthersHoldItsLocks(t *testing.T) {
	store, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	message := taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "Examine latency"}
	_, err := td.SubmitInteraction(message)
	testassert.Must(t, err)
	observer := observe(t, store, td)
	testassert.Must(t, td.Close())
	for name, path := range map[string]string{"run": filepath.Join(td.Dir, ".run.lock"), "maintenance": filepath.Join(store.Root, ".maintenance.lock")} {
		t.Run(name, func(t *testing.T) {
			held, err := os.OpenFile(path, os.O_RDWR, 0)
			testassert.Must(t, err)
			defer func() { testassert.Must(t, held.Close()) }()
			testassert.Must(t, unix.Flock(int(held.Fd()), unix.LOCK_EX|unix.LOCK_NB))
			receipt, err := observer.SubmitInteraction(message)
			testassert.Must(t, err)
			state, err := observer.InteractionState()
			testassert.Must(t, err)
			if receipt.State != "rejected" || !state.Closed {
				t.Fatalf("receipt %+v, state %+v", receipt, state)
			}
			late := message
			late.ID = strings.Repeat("b", 32)
			if receipt, err = observer.SubmitInteraction(late); !errors.Is(err, taskinteraction.ErrInteractionClosed) {
				t.Fatalf("accepted for a dead runner: %+v, %v", receipt, err)
			}
		})
	}
}

// lastWork lets the runner work once more just before somebody tries its inbox.
type lastWork struct {
	faultfixture.BaseFaultInjector
	run func()
}

func (*lastWork) OnLockFileBarrier(string) error      { return nil }
func (*lastWork) OnLockParentDirBarrier(string) error { return nil }
func (w *lastWork) OnFlock(path string, _ int) error {
	if run := w.run; run != nil && filepath.Base(path) == ".inbox.lock" {
		w.run = nil
		run()
	}
	return nil
}

func TestALookThatFindsTheEndKnowsTheRunnersLastRecords(t *testing.T) {
	store, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	message := taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "Examine latency"}
	_, err := td.SubmitInteraction(message)
	testassert.Must(t, err)
	observer := observe(t, store, td)
	var workErr error
	store.SetFaultInjector(&lastWork{run: func() {
		_, takeErr := td.NextInteraction()
		workErr = errors.Join(takeErr, td.CloseInbox())
	}})
	defer store.SetFaultInjector(nil)
	state, err := observer.InteractionState()
	testassert.Must(t, errors.Join(err, workErr))
	if !state.Closed || len(state.Deliveries) != 1 || state.Deliveries[0].State != "unknown" {
		t.Fatalf("a message the runner took: %+v", state)
	}
}

// stuckUnlock refuses the first unlock of the inbox before the system sees it.
type stuckUnlock struct {
	faultfixture.BaseFaultInjector
	refused bool
}

func (*stuckUnlock) OnLockFileBarrier(string) error      { return nil }
func (*stuckUnlock) OnLockParentDirBarrier(string) error { return nil }
func (u *stuckUnlock) OnFlock(path string, operation int) error {
	if u.refused || filepath.Base(path) != ".inbox.lock" || operation&unix.LOCK_UN == 0 {
		return nil
	}
	u.refused = true
	return unix.EIO
}

// The runner stops reading whether or not the unlock works, and it can then
// hold the task for a long time.
func TestAnInboxClosesEvenWhenItsUnlockFails(t *testing.T) {
	store, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	observer := observe(t, store, td)
	store.SetFaultInjector(&stuckUnlock{})
	defer store.SetFaultInjector(nil)
	if err := td.CloseInbox(); !errors.Is(err, unix.EIO) {
		t.Fatalf("failed unlock hidden: %v", err)
	}
	receipt, err := observer.SubmitInteraction(taskinteraction.InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", Text: "late"})
	if !errors.Is(err, taskinteraction.ErrInteractionClosed) {
		t.Fatalf("accepted after the inbox closed: %+v, %v", receipt, err)
	}
}

// inboxLooks counts how often anyone tries the inbox lock.
type inboxLooks struct {
	faultfixture.BaseFaultInjector
	count int
}

func (*inboxLooks) OnLockFileBarrier(string) error      { return nil }
func (*inboxLooks) OnLockParentDirBarrier(string) error { return nil }
func (l *inboxLooks) OnFlock(path string, _ int) error {
	if filepath.Base(path) == ".inbox.lock" {
		l.count++
	}
	return nil
}

// The runner takes the lock without waiting, so an early look could stop it.
func TestNobodyTriesTheInboxLockBeforeTheProviderIsReady(t *testing.T) {
	store, td := interactionfixture.Begin(t, interactionfixture.DefaultBudget)
	observer := observe(t, store, td)
	looks := &inboxLooks{}
	store.SetFaultInjector(looks)
	defer store.SetFaultInjector(nil)
	state, err := observer.InteractionState()
	testassert.Must(t, err)
	if looks.count != 0 || state.Closed {
		t.Fatalf("%d looks, state %+v", looks.count, state)
	}
	testassert.Must(t, td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "ready", TurnID: "turn-1", Capabilities: &taskinteraction.InteractionCapabilities{Version: taskinteraction.CurrentVersion, Steering: true}}))
	state, err = observer.InteractionState()
	testassert.Must(t, err)
	if looks.count == 0 || state.Closed {
		t.Fatalf("%d looks, state %+v", looks.count, state)
	}
}

func TestInteractionReservationRequiresRunnerOwnership(t *testing.T) {
	store, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	observer, err := store.OpenTask(td.TaskID)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, observer.Close()) })
	if _, err = observer.NextInteraction(); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("observer got delivery authority: %v", err)
	}
}

func TestInteractionConcurrentRetryHasOneDurableMessage(t *testing.T) {
	_, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	message := taskinteraction.InteractionMessage{ID: strings.Repeat("d", 32), Kind: "steer", Text: "once"}
	const callers = 8
	ready := make(chan struct{}, callers)
	start := make(chan struct{})
	results := make(chan error, callers)
	for range callers {
		go func() {
			ready <- struct{}{}
			<-start
			_, err := td.SubmitInteraction(message)
			results <- err
		}()
	}
	for range callers {
		<-ready
	}
	close(start)
	// Join every submission before an assertion can release the fixture.
	var submissionErrors [callers]error
	for index := range submissionErrors {
		submissionErrors[index] = <-results
	}
	testassert.Must(t, errors.Join(submissionErrors[:]...))
	events, _, err := td.InteractionEvents(0)
	testassert.Must(t, err)
	count := 0
	for _, event := range events {
		if event.Kind == "message" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("concurrent retries created %d messages", count)
	}
}

func TestInteractionUncertainReservationNeverAuthorizesWrite(t *testing.T) {
	store, td := interactionfixture.Start(t, interactionfixture.DefaultBudget)
	message := taskinteraction.InteractionMessage{ID: strings.Repeat("e", 32), Kind: "steer", Text: "once"}
	_, err := td.SubmitInteraction(message)
	testassert.Must(t, err)
	injector := stagefixture.Inject(stagefixture.PostLink)
	store.SetFaultInjector(injector)
	next, err := td.NextInteraction()
	if err == nil || next != nil {
		t.Fatalf("uncertain reservation authorized delivery: %+v %v", next, err)
	}
	injector.AllowPostLink()
	next, err = td.NextInteraction()
	testassert.Must(t, err)
	if next != nil {
		t.Fatal("ambiguous reservation replayed after barrier recovery")
	}
	receipt, err := td.SubmitInteraction(message)
	testassert.Must(t, err)
	if receipt.State != "unknown" {
		t.Fatalf("uncertain reservation reported as certain: %+v", receipt)
	}
}
