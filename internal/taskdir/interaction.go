package taskdir

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/reason"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/startedrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactiondeadline"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionjournal"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionpage"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interactionqueue"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

// BeginInteraction is available only to the runner after its start permit is consumed.
func (td *TaskDir) BeginInteraction() error {
	state, err := td.ownedRunner()
	if err != nil {
		return err
	}
	if state.sealed || state.poisoned != nil {
		state.mu.Unlock()
		return task.ErrEvidenceFault
	}
	state.mu.Unlock()
	if _, err = td.configuredInteractionRequest(); err != nil {
		return err
	}
	if err = td.store.mkdir(filepath.Join(td.Dir, "interaction"), td.store.faultInjector); err != nil {
		return err
	}
	if err = td.openInbox(); err != nil {
		return err
	}
	lock, err := td.store.openLock(filepath.Join(td.Dir, ".interaction.lock"), filelease.LockLevelRun)
	if err != nil {
		return err
	}
	return lock.Close()
}

func (td *TaskDir) withInteraction(fn func() error) error {
	return td.withInteractionContext(context.Background(), fn)
}

func (td *TaskDir) withInteractionContext(parent context.Context, fn func() error) (resultErr error) {
	lock, err := td.store.openExistingLock(filepath.Join(td.Dir, ".interaction.lock"), filelease.LockLevelRun)
	if err != nil {
		if task.RecordAbsent(err) {
			_, requestErr := td.configuredInteractionRequest()
			if errors.Is(requestErr, taskinteraction.ErrInteractionUnavailable) {
				return requestErr
			}
			return errors.Join(err, requestErr)
		}
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, lock.Close()) }()
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	if err = lock.LockEX(ctx); err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, lock.Unlock()) }()
	return fn()
}

// The immutable request owns interaction opt-in. A noninteractive task never
// creates an interaction lock; absent optional machinery is unsupported, while
// unreadable or corrupt task records keep their concrete failure causes.
func (td *TaskDir) configuredInteractionRequest() (*taskspec.TaskRecord, error) {
	req, _, err := td.PreparedRecords()
	if err != nil {
		return nil, err
	}
	if !req.RequestedConfig.Interactive {
		return nil, &taskinteraction.UnavailableError{Reason: taskinteraction.NotInteractive}
	}
	return req, nil
}

func (td *TaskDir) interactionRecords() ([]taskinteraction.InteractionEvent, interactionjournal.Snapshot, error) {
	state := interactionjournal.New()
	events, err := td.laterInteractionRecords(&state)
	if err != nil {
		return nil, state, err
	}
	return events, state, nil
}

// laterInteractionRecords applies every record after state's cursor. Beside an
// error it returns the records that were applied before it.
func (td *TaskDir) laterInteractionRecords(state *interactionjournal.Snapshot) ([]taskinteraction.InteractionEvent, error) {
	var events []taskinteraction.InteractionEvent
	for {
		sequence := state.Cursor + 1
		path := filepath.Join(td.Dir, "interaction", interactionjournal.Name(sequence))
		data, err := td.store.readBytes(path, controlrecord.MaxControlRecordSize)
		if task.RecordAbsent(err) {
			return events, nil
		}
		if err != nil {
			return events, err
		}
		event, err := state.Apply(td.store.RootID, td.TaskID, sequence, data)
		if err != nil {
			return events, err
		}
		events = append(events, event)
	}
}

func (td *TaskDir) appendInteraction(state interactionjournal.Snapshot, event taskinteraction.InteractionEvent) error {
	return td.appendInteractionContext(context.Background(), state, event)
}

func (td *TaskDir) appendInteractionContext(ctx context.Context, state interactionjournal.Snapshot, event taskinteraction.InteractionEvent) error {
	if event.Delivery != nil {
		delivery := *event.Delivery
		var err error
		if delivery.Reason, err = reason.Bound(delivery.Reason); err != nil {
			return err
		}
		event.Delivery = &delivery
	}
	var err error
	if event.StdoutBytes, err = td.outputBefore(state, event); err != nil {
		return err
	}
	name, data, err := state.Encode(td.store.RootID, td.TaskID, event)
	if err != nil {
		return err
	}
	_, cleanup, err := td.store.stageReaderContext(ctx, filepath.Join(td.Dir, "interaction"), name, bytes.NewReader(data), td.store.faultInjector)
	return errors.Join(err, cleanup)
}

// outputBefore measures the captured stdout for an event that is about to be
// saved. The caller holds the interaction lock, so the sizes never fall from one
// event to the next. The runner writes a line before it acts on it, so an event
// that a line caused is measured after that line.
func (td *TaskDir) outputBefore(state interactionjournal.Snapshot, event taskinteraction.InteractionEvent) (*int64, error) {
	capabilities := state.Capabilities
	if event.Capabilities != nil {
		capabilities = *event.Capabilities
	}
	if !capabilities.AcceptsVersion4() {
		return nil, nil
	}
	size, err := td.fileSize(filepath.Join("raw", "stdout"))
	if err != nil && !task.RecordAbsent(err) {
		return nil, err
	}
	return &size, nil
}

// RecordInteraction publishes only runner-observed protocol transitions.
func (td *TaskDir) RecordInteraction(event taskinteraction.InteractionEvent) error {
	owned, err := td.ownedRunner()
	if err != nil {
		return err
	}
	if owned.sealed || owned.poisoned != nil {
		owned.mu.Unlock()
		return task.ErrEvidenceFault
	}
	owned.mu.Unlock()
	return td.withInteraction(func() error {
		_, state, err := td.interactionRecords()
		if err != nil {
			return err
		}
		err = td.appendInteraction(state, event)
		if errors.Is(err, controlrecord.ErrControlRecordTooBig) && state.TooLargeAlone(td.store.RootID, td.TaskID, event) {
			return &taskinteraction.EventTooLargeError{Kind: event.Kind}
		}
		return err
	})
}

// JournaledInteraction returns what the journal alone holds. InteractionState
// also applies the records and the deadline that end an interaction for others.
func (td *TaskDir) JournaledInteraction() (taskinteraction.InteractionState, error) {
	_, state, err := td.interactionRecords()
	return state.InteractionState, err
}

func (td *TaskDir) InteractionState() (taskinteraction.InteractionState, error) {
	_, state, err := td.observedInteraction(context.Background())
	return state, err
}

func (td *TaskDir) observedInteraction(ctx context.Context) ([]taskinteraction.InteractionEvent, taskinteraction.InteractionState, error) {
	events, state, err := td.interactionRecords()
	if err != nil {
		return events, state.InteractionState, err
	}
	observed, err := td.observeInteraction(ctx, state.InteractionState)
	if err != nil || state.Closed || !observed.Closed {
		return events, observed, err
	}
	// The runner may have recorded more before it ended than was read above.
	later, err := td.laterInteractionRecords(&state)
	events = append(events, later...)
	if err != nil {
		return events, state.InteractionState, err
	}
	observed, err = td.observeInteraction(ctx, state.InteractionState)
	return events, observed, err
}

// observeInteraction applies every record that ends an interaction, not only
// the journal's own closed event.
func (td *TaskDir) observeInteraction(ctx context.Context, state taskinteraction.InteractionState) (taskinteraction.InteractionState, error) {
	if state.Closed {
		return state, nil
	}
	openErr := td.interactionOpen(ctx, state)
	if prooferr.DecisionIs(openErr, taskinteraction.ErrInteractionClosed) {
		return endedByRecords(state), nil
	}
	if openErr != nil && !errors.Is(openErr, taskinteraction.ErrInteractionUnavailable) {
		return state, openErr
	}
	return state, nil
}

// endedByRecords ends a state whose journal has no closed event. The previous
// release left queued messages as they were here and wrote no pending list.
func endedByRecords(state taskinteraction.InteractionState) taskinteraction.InteractionState {
	if state.Capabilities.AcceptsVersion2() {
		return taskinteraction.Ended(state)
	}
	state.Closed, state.PendingRequests = true, nil
	return state
}

// InteractionEvents returns a bounded page. The cursor advances only over returned records.
func (td *TaskDir) InteractionEvents(after uint64) ([]taskinteraction.InteractionEvent, uint64, error) {
	events, state, err := td.interactionRecords()
	if err != nil {
		return nil, after, err
	}
	return interactionpage.Events(events, state.InteractionState, after)
}

// interactionEndRecorded reports whether saved records alone prove the end.
// They stay valid in a copied root, where leases and clocks do not.
func (td *TaskDir) interactionEndRecorded() (bool, error) {
	if finished, err := td.sealedOrPublished(); err != nil || finished {
		return finished, err
	}
	return td.interactionStopped()
}

func (td *TaskDir) interactionStopped() (bool, error) {
	stops, err := td.ReadStopRecords()
	return len(stops) > 0, err
}

func (td *TaskDir) interactionOpen(ctx context.Context, state taskinteraction.InteractionState) error {
	finished, err := td.sealedOrPublished()
	if err != nil {
		return err
	}
	if finished {
		return taskinteraction.ErrInteractionClosed
	}
	req, err := td.configuredInteractionRequest()
	if err != nil {
		return err
	}
	stopped, err := td.interactionStopped()
	if err != nil {
		return err
	}
	if stopped {
		return taskinteraction.ErrInteractionClosed
	}
	// A queued task has no runner yet. Once the launch guard exists, loss of
	// the runner is terminal even if it crashed before recording its start.
	consumed, err := td.store.entryExists(filepath.Join(td.Dir, "provider.start"))
	if err != nil {
		return err
	}
	if !consumed {
		// Its deadline or a stop can close a task before its launch.
		closed, closureErr := td.lifetimeClosed(ctx)
		if closureErr != nil {
			return closureErr
		}
		if closed {
			return taskinteraction.ErrInteractionClosed
		}
		return &taskinteraction.UnavailableError{Reason: taskinteraction.NotStarted}
	}
	lost, err := td.interactionRunnerLost(ctx, state)
	if err != nil {
		return err
	}
	if lost {
		return taskinteraction.ErrInteractionClosed
	}
	return td.interactionDeadlineOpen(req, state)
}

// interactionRunnerLost reports that no runner will read another message. The
// inbox lock decides. A runner of an older release has none: then a free run
// lock or proven closure decides. That stays ambiguous for a moment, because
// maintenance and settlement checks hold the run lock too.
func (td *TaskDir) interactionRunnerLost(ctx context.Context, state taskinteraction.InteractionState) (bool, error) {
	if owned, err := td.ownedRunner(); err == nil {
		owned.mu.Unlock()
		return false, nil
	}
	if ready := state.TurnID != ""; ready {
		if closed, err := td.inboxClosed(); !task.RecordAbsent(err) {
			return closed, err
		}
	}
	released, err := td.RunnerLeaseReleased()
	if err != nil || released {
		return released, err
	}
	return td.lifetimeClosed(ctx)
}

func (td *TaskDir) lifetimeClosed(ctx context.Context) (bool, error) {
	evidence, err := lifetimeread.LoadEvidence(ctx, td)
	if err != nil {
		return false, err
	}
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	return closure.Closed(), err
}

func (td *TaskDir) interactionDeadlineOpen(req *taskspec.TaskRecord, state taskinteraction.InteractionState) error {
	var started startedrecord.ProviderStartedRecord
	err := td.store.readRecord(filepath.Join(td.Dir, "provider.started.json"), &started)
	if task.RecordAbsent(err) {
		return &taskinteraction.UnavailableError{Reason: taskinteraction.NotReady}
	}
	if err != nil {
		return err
	}
	return interactiondeadline.Open(req, state, started, time.Now)
}

// InteractionReceipt reports one admitted message. AuthorDropped means the
// task's runner predates author labels, so the message was stored without one.
type InteractionReceipt struct {
	Delivery      taskinteraction.InteractionDelivery
	AuthorDropped bool
}

// SubmitInteraction is idempotent by message ID and does not contact a provider.
func (td *TaskDir) SubmitInteraction(message taskinteraction.InteractionMessage) (taskinteraction.InteractionDelivery, error) {
	receipt, err := td.SubmitInteractionContext(context.Background(), message, nil)
	return receipt.Delivery, err
}

// AdmissionCheck is a caller's own reason to refuse a message it would newly record.
type AdmissionCheck func(taskinteraction.InteractionMessage, taskinteraction.InteractionState) error

// SubmitInteractionContext retains the caller lifetime while recording an idempotent inbox message.
// An optional check sees the state the message would join. A repeat of a recorded
// message still returns its receipt, and a lost reply its winner, without it.
func (td *TaskDir) SubmitInteractionContext(ctx context.Context, message taskinteraction.InteractionMessage, check AdmissionCheck) (receipt InteractionReceipt, resultErr error) {
	if err := td.journalBegun(ctx); err != nil {
		return receipt, err
	}
	resultErr = td.withInteractionContext(ctx, func() error {
		events, state, err := td.interactionRecords()
		if err != nil {
			return err
		}
		if message.Author != "" && !state.Capabilities.AcceptsVersion2() {
			message.Author, receipt.AuthorDropped = "", true
		}
		settled := false
		if receipt.Delivery, settled, err = td.settledInteraction(ctx, message, events, state.InteractionState); settled || err != nil {
			return err
		}
		if err = td.interactionOpen(ctx, state.InteractionState); err != nil {
			return err
		}
		if check != nil {
			if err = check(message, state.InteractionState); err != nil {
				return err
			}
		}
		if err = interactionqueue.Prepare(&message, state.InteractionState); err != nil {
			return err
		}
		if err = td.appendInteractionContext(ctx, state, taskinteraction.InteractionEvent{Kind: "message", Message: &message}); err != nil {
			return refusedForSize(err)
		}
		receipt.Delivery = taskinteraction.InteractionDelivery{MessageID: message.ID, State: "queued"}
		return nil
	})
	return receipt, resultErr
}

// refusedForSize blames the message for a record that is too large itself. Such
// a record is measured before anything is staged.
func refusedForSize(err error) error {
	var tooLarge *interactionpage.RecordTooLargeError
	if errors.As(err, &tooLarge) {
		return &taskinteraction.TooLargeError{Limit: tooLarge.Limit}
	}
	return err
}

// journalBegun refuses a message while the runner has not made its journal. The
// launch mark comes before the journal, so its absence alone does not say
// whether the task waits, starts or has ended. A task that recorded its start
// has had a journal; then the missing lock stays the fault it is.
func (td *TaskDir) journalBegun(ctx context.Context) error {
	begun, err := td.store.entryExists(filepath.Join(td.Dir, ".interaction.lock"))
	if err != nil || begun {
		return err
	}
	if _, err = td.configuredInteractionRequest(); err != nil {
		return err
	}
	return td.interactionOpen(ctx, taskinteraction.InteractionState{})
}

// settledInteraction answers a message from what the journal already holds: the
// first receipt of the same message, or the reply that won its request. The
// receipt says what InteractionState says, also when the runner died.
func (td *TaskDir) settledInteraction(ctx context.Context, message taskinteraction.InteractionMessage, events []taskinteraction.InteractionEvent, state taskinteraction.InteractionState) (taskinteraction.InteractionDelivery, bool, error) {
	existing, replayed, err := interactionqueue.Replay(message, events, state)
	if err == nil && replayed && existing.State == "queued" {
		// Only a message still waiting depends on whether the runner lives.
		if state, err = td.observeInteraction(ctx, state); err == nil {
			existing, _, err = interactionqueue.Replay(message, events, state)
		}
	}
	if err != nil {
		return existing, true, err
	}
	winner := ""
	if !replayed {
		if winner = interactionqueue.Winner(message, events); winner == "" {
			return existing, false, nil
		}
	}
	if err = td.confirmInteractions(); err != nil {
		return existing, true, err
	}
	if winner != "" {
		return existing, true, &taskinteraction.ReplyConflictError{RequestID: message.RequestID, WinnerMessageID: winner}
	}
	return existing, true, nil
}

// confirmInteractions proves earlier messages durable before a caller acts on
// them. A visible link may have survived a failed directory barrier.
func (td *TaskDir) confirmInteractions() error {
	directory := filepath.Join(td.Dir, "interaction")
	if td.store.faultInjector != nil {
		if err := td.store.faultInjector.OnDirBarrier(directory); err != nil {
			return err
		}
	}
	return td.store.barrierDir(directory)
}

// NextInteraction reserves a single delivery before any bytes enter native stdin.
// An attempted message is never selected again, even after a crash.
func (td *TaskDir) NextInteraction() (message *taskinteraction.InteractionMessage, resultErr error) {
	owned, err := td.ownedRunner()
	if err != nil {
		return nil, err
	}
	if owned.sealed || owned.poisoned != nil {
		owned.mu.Unlock()
		return nil, task.ErrEvidenceFault
	}
	owned.mu.Unlock()
	resultErr = td.withInteraction(func() error {
		events, state, err := td.interactionRecords()
		if err != nil {
			return err
		}
		if err = td.interactionOpen(context.Background(), state.InteractionState); err != nil {
			return err
		}
		next, delivery := interactionqueue.Next(events, state.InteractionState)
		if next == nil {
			return nil
		}
		if err = td.appendInteraction(state, taskinteraction.InteractionEvent{Kind: "delivery", Delivery: &delivery}); err != nil {
			return err
		}
		if delivery.State != "rejected" {
			message = next
		}

		return nil
	})
	return message, resultErr
}

// SealInteraction snapshots the closed journal into the sealed raw evidence set.
func (td *TaskDir) SealInteraction() error {
	owned, err := td.ownedRunner()
	if err != nil {
		return err
	}
	invalid := owned.sealed || owned.poisoned != nil
	owned.mu.Unlock()
	if invalid {
		return task.ErrEvidenceFault
	}
	return td.withInteraction(func() error {
		events, state, err := td.interactionRecords()
		if err != nil {
			return err
		}
		if !state.Closed {
			if err = td.appendInteraction(state, taskinteraction.InteractionEvent{Kind: "closed"}); err != nil {
				return err
			}
			events, _, err = td.interactionRecords()
			if err != nil {
				return err
			}
		}
		data, err := interactionjournal.Transcript(events)
		if err != nil {
			return err
		}
		return td.writeInteractionEvidence(data)
	})
}

func (td *TaskDir) writeInteractionEvidence(data []byte) error {
	state, err := td.ownedRunner()
	if err != nil {
		return err
	}
	defer state.mu.Unlock()
	if state.sealed || state.poisoned != nil {
		return task.ErrEvidenceFault
	}
	_, cleanup, err := td.store.stageAndCommit(filepath.Join(td.Dir, "raw"), "interaction", data, td.store.faultInjector)
	return errors.Join(err, cleanup)
}
