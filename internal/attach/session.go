// Package attach lets a person or program watch one task: what it says, what it
// asks and how it ends. It only reads saved records; messages for the task go
// through the caller's Submit.
package attach

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/attach/cursor"
	"github.com/hishamkaram/delegation-layer/internal/attach/ending"
	"github.com/hishamkaram/delegation-layer/internal/attach/input"
	"github.com/hishamkaram/delegation-layer/internal/attach/lines"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/workingdetail"
)

const (
	// Output and questions are looked for this often, less while nothing comes.
	shortestPause = 100 * time.Millisecond
	longestPause  = 500 * time.Millisecond
	// Reading the state proves the task's records again, brief included.
	stateInterval = time.Second
	// Records that prove nothing are given this long to be completed.
	unprovenLimit = 5 * time.Second
	// A finished runner lets go of its task shortly after it saved the result.
	releaseLimit = 5 * time.Second
)

// ExitRejected is the exit status after a rejected result.
const ExitRejected = 4

type Options struct {
	// All starts with the first output instead of the last tailBytes.
	All bool
	// Native also sends stdout and stderr as captured.
	Native bool
	// After continues an earlier watch.
	After string
	// Input holds messages for the task. Submit answers each of its lines. Both
	// are set or neither is.
	Input  *input.Reader
	Submit Submit
}

// Submit saves the message of one line, or says why it was refused.
type Submit func(context.Context, input.Line) record.Submission

// Emit receives records in order. A slow receiver only delays this watch.
type Emit func(record.Record) error

// StoppedError ends a watch whose task has not provably ended.
type StoppedError struct {
	// CollectRequired means that `delegate collect` has to save the result.
	CollectRequired bool
	State           activity.State
	Cause           error
}

func (e *StoppedError) Error() string {
	if e.CollectRequired {
		return "the task's output is saved but its result was never published"
	}
	return fmt.Sprintf("the task's records do not say what happened (%s)", e.State.Reason)
}

func (e *StoppedError) Unwrap() error { return e.Cause }

// EmitError is a refusal of the receiver. It says nothing about the task.
type EmitError struct{ Cause error }

func (e *EmitError) Error() string { return "sending a record: " + e.Cause.Error() }
func (e *EmitError) Unwrap() error { return e.Cause }

type session struct {
	store     *taskdir.ReadOnlyStore
	catalog   provider.Catalog
	request   *taskspec.TaskRecord
	converter display.Converter
	form      record.OutputForm
	emit      Emit
	input     *input.Reader
	submit    Submit

	cursor  cursor.Cursor
	streams []*stream
	journal *journal
	state   string
	// shown is the size of stdout whose finished lines were all sent.
	shown int64
	// checked is when the state was read last, unproven since when it proves
	// nothing.
	checked, unproven time.Time
}

// Run sends records until the task ends and returns the exit status. Beside an
// error it returns the cursor to continue with, if the watch had started.
// A failed read of the store that is only an absence means that it has no such
// task.
func Run(ctx context.Context, store *taskdir.ReadOnlyStore, catalog provider.Catalog, id string, options Options, emit Emit) (exit int, after string, resultErr error) {
	exit, after, err := run(ctx, store, catalog, id, options, emit)
	if !readFault(err) {
		return exit, after, err
	}
	return exit, after, damagedNotMissing(ctx, store, id, err)
}

// readFault reports an error of the task's records alone. An absence that the
// receiver or the input met is not theirs, and an unproven end names its own.
func readFault(err error) bool {
	var refused *EmitError
	var broken *input.ReadError
	var stopped *StoppedError
	return !errors.As(err, &refused) && !errors.As(err, &broken) && !errors.As(err, &stopped)
}

func run(ctx context.Context, store *taskdir.ReadOnlyStore, catalog provider.Catalog, id string, options Options, emit Emit) (exit int, after string, resultErr error) {
	saved, err := store.ReadTaskReadRecords(ctx, id)
	if err != nil {
		return 1, "", fmt.Errorf("reading the request of task %s: %w", id, err)
	}
	s := &session{store: store, catalog: catalog, request: saved.Request, emit: emit, input: options.Input, submit: options.Submit, form: record.NativeOnly, journal: newJournal(store, id)}
	if converter, found := catalog.Display(*saved.Request); found {
		s.converter, s.form = converter, record.Common
	}
	s.cursor = cursor.New(store.RootID(), id, s.converter.Revision, options.Native)
	if options.After != "" {
		if s.cursor, err = cursor.Resume(options.After, s.cursor); err != nil {
			return 2, "", err
		}
	}
	if ended := s.cursor.Ended; ended != nil {
		if *ended != 0 && *ended != ExitRejected {
			return 2, "", fmt.Errorf("%w: no watch ends that way", cursor.ErrInvalid)
		}
		return *ended, options.After, nil
	}
	defer func() { resultErr = errors.Join(resultErr, closeStreams(s.streams)) }()
	if err = s.start(ctx, options); err != nil {
		// Its cursor does not say yet what a new watch skips.
		return 1, options.After, err
	}
	if exit, err = s.watch(ctx); err == nil {
		return exit, "", nil
	}
	after, encodeErr := s.cursor.Encode()
	return 1, after, errors.Join(err, encodeErr)
}

// damagedNotMissing tells a task that lost a record from one that is not there.
func damagedNotMissing(ctx context.Context, store *taskdir.ReadOnlyStore, id string, err error) error {
	if !task.RecordAbsent(err) {
		return err
	}
	exists, existsErr := store.ConnectorTaskEntryExistsContext(ctx, id)
	if existsErr != nil || !exists {
		return errors.Join(err, existsErr)
	}
	// The cause stays text: wrapped, it would still say that the task is absent.
	return fmt.Errorf("%w: a record of the task is missing: %s", task.ErrEvidenceFault, err.Error())
}

// start chooses every starting place before the first record is sent.
func (s *session) start(ctx context.Context, options Options) error {
	if s.form == record.Common {
		s.streams = append(s.streams, &stream{name: stdout, position: &s.cursor.Output, send: s.sendOutput})
	}
	if options.Native {
		s.streams = append(s.streams,
			&stream{name: stdout, position: &s.cursor.NativeStdout, send: s.sendNative},
			&stream{name: stderr, position: &s.cursor.NativeStderr, send: s.sendNative})
	}
	for _, followed := range s.streams {
		if err := followed.open(ctx, s.store, s.request.TaskID); err != nil {
			return err
		}
	}
	if options.After != "" || options.All {
		return nil
	}
	return s.skipToTails()
}

// skipToTails starts a new watch near the end of the output so far. Both forms
// of stdout start at the same line, so one number says what was skipped.
func (s *session) skipToTails() error {
	tails := map[string]int64{}
	for _, followed := range s.streams {
		tail, chosen := tails[followed.name]
		if !chosen {
			var err error
			if tail, err = followed.tail(); err != nil {
				return err
			}
			tails[followed.name] = tail
		}
		followed.skipTo(tail)
	}
	s.cursor.Omitted = cursor.Omitted{Stdout: tails[stdout], Stderr: tails[stderr]}
	return nil
}

func (s *session) watch(ctx context.Context) (int, error) {
	pause, heard := shortestPause, false
	for {
		// The state goes first, so it already knows the questions that follow.
		until := s.look(ctx)
		arrived := s.journal.read(ctx)
		decision, stopped, err := s.decide(ctx, arrived)
		if err != nil {
			return 0, err
		}
		moved, err := s.deliver(ctx, until, false)
		if err = errors.Join(err, stopped); err != nil {
			return 0, err
		}
		if decision != ending.Watch {
			if exit, ended, endErr := s.settle(ctx, decision); endErr != nil || ended {
				return exit, endErr
			}
		}
		// The runner also takes the journal to look for messages. It pauses for
		// longer than the shortest pause, so a look soon finds the journal free.
		if arrived || moved || heard || until.held {
			pause = shortestPause
		} else {
			pause = min(pause*3/2, longestPause)
		}
		if heard, err = s.listen(ctx, pause); err != nil {
			return 0, err
		}
	}
}

// decide checks the state when it is due. Records that prove nothing are
// watched until they had time to be completed; then stopped says so.
func (s *session) decide(ctx context.Context, arrived bool) (decision ending.Decision, stopped, err error) {
	if !arrived && time.Since(s.checked) < stateInterval {
		return ending.Watch, nil, nil
	}
	observed, err := s.observe(ctx)
	if err != nil {
		return ending.Watch, nil, err
	}
	s.checked = time.Now()
	decision = ending.Decide(observed)
	if decision != ending.Unproven {
		s.unproven = time.Time{}
		return decision, nil, nil
	}
	if s.unproven.IsZero() {
		s.unproven = s.checked
	}
	if s.checked.Sub(s.unproven) >= unprovenLimit {
		stopped = &StoppedError{State: observed.State, Cause: observed.Fault}
	}
	return ending.Watch, stopped, nil
}

// observe reads the state and sends it if it changed. Only a task that is gone
// is an error here; damaged records are an unproven state.
func (s *session) observe(ctx context.Context) (activity.Observation, error) {
	observed, err := activity.Read(ctx, s.journal, s.request.TaskID)
	if err != nil && (ctx.Err() != nil || !observed.Evidence.Exists) {
		return observed, err
	}
	if !observed.Evidence.Exists {
		return observed, fmt.Errorf("task %s: %w", s.request.TaskID, os.ErrNotExist)
	}
	observed.Fault = errors.Join(observed.Fault, err)
	// A watch goes on without the detail; its streams report unreadable output.
	if workingdetail.Fill(ctx, s.store, s.catalog, s.request.TaskID, &observed.State) != nil {
		observed.State.Detail = ""
	}
	return observed, s.sendState(observed.State)
}

// deliver sends everything new: each event after the stdout that it followed,
// then stdout within the horizon, then stderr. ended also sends an unfinished
// last line.
func (s *session) deliver(ctx context.Context, until horizon, ended bool) (moved bool, err error) {
	if until.err != nil {
		return false, until.err
	}
	if err = s.sendOmitted(); err != nil {
		return false, err
	}
	if moved, err = s.sendJournal(ctx); err != nil {
		return moved, err
	}
	advanced, err := s.advanceStdout(ctx, until.size, ended)
	if moved = moved || advanced; err != nil {
		return moved, err
	}
	for _, followed := range s.streams {
		if followed.name == stdout {
			continue
		}
		size, observeErr := followed.observe(ctx, s.store, s.request.TaskID)
		if observeErr != nil {
			return moved, observeErr
		}
		advanced, err = followed.advance(ctx, size, ended)
		if moved = moved || advanced; err != nil {
			return moved, err
		}
	}
	return moved, nil
}

// advanceStdout sends both forms of stdout up to the same size.
func (s *session) advanceStdout(ctx context.Context, size int64, ended bool) (moved bool, err error) {
	for _, followed := range s.streams {
		if followed.name != stdout {
			continue
		}
		advanced, advanceErr := followed.advance(ctx, size, ended)
		if moved = moved || advanced; advanceErr != nil {
			return moved, advanceErr
		}
	}
	s.shown = max(s.shown, size)
	return moved, nil
}

func (s *session) send(sent record.Record) error {
	encoded, err := s.cursor.Encode()
	if err != nil {
		return err
	}
	sent.TaskID, sent.Cursor = s.request.TaskID, encoded
	if err = s.emit(sent); err != nil {
		return &EmitError{Cause: err}
	}
	return nil
}

// sendJournal sends the new events and reports whether stdout moved with them.
func (s *session) sendJournal(ctx context.Context) (moved bool, err error) {
	for _, event := range s.journal.take() {
		if event.Sequence <= s.cursor.Journal {
			continue
		}
		advanced, placeErr := s.place(ctx, &event)
		if moved = moved || advanced; placeErr != nil {
			return moved, placeErr
		}
		s.cursor.Journal = event.Sequence
		if err = s.sendEvent(event); err != nil {
			return moved, err
		}
	}
	if s.journal.fault != nil {
		return moved, s.journal.fault
	}
	if s.journal.follower.Sequence() < s.cursor.Journal {
		return moved, fmt.Errorf("%w: interaction records that were already sent are missing", task.ErrEvidenceFault)
	}
	return moved, nil
}

// place sends the stdout that the event followed. A place that stdout never
// reached says nothing, so the event loses it.
func (s *session) place(ctx context.Context, event *taskinteraction.InteractionEvent) (moved bool, err error) {
	if event.StdoutBytes == nil || !s.follows(stdout) {
		return false, nil
	}
	if *event.StdoutBytes > s.shown {
		size, observeErr := s.observeStdout(ctx)
		if observeErr != nil {
			return false, observeErr
		}
		if *event.StdoutBytes > size {
			event.StdoutBytes = nil
			return false, nil
		}
	}
	return s.advanceStdout(ctx, *event.StdoutBytes, false)
}

func (s *session) follows(name string) bool {
	return slices.ContainsFunc(s.streams, func(followed *stream) bool { return followed.name == name })
}

func (s *session) sendEvent(event taskinteraction.InteractionEvent) error {
	switch {
	case event.Request != nil:
		return s.send(record.Record{Type: record.TypeQuestion, Question: &record.Question{Sequence: event.Sequence, StdoutBytes: event.StdoutBytes, InteractionRequest: *event.Request}})
	case event.Message != nil:
		return s.send(record.Record{Type: record.TypeMessage, Message: &record.Message{Sequence: event.Sequence, StdoutBytes: event.StdoutBytes, InteractionMessage: *event.Message}})
	case event.Delivery != nil:
		return s.send(record.Record{Type: record.TypeDelivery, Delivery: &record.Delivery{Sequence: event.Sequence, StdoutBytes: event.StdoutBytes, InteractionDelivery: *event.Delivery}})
	}
	// The other events only change the state, which has its own record.
	return nil
}

func (s *session) sendOmitted() error {
	pending := s.cursor.Omitted
	if pending == (cursor.Omitted{}) {
		return nil
	}
	s.cursor.Omitted = cursor.Omitted{}
	return s.send(record.Record{Type: record.TypeOmitted, Omitted: &record.Omitted{StdoutBytes: pending.Stdout, StderrBytes: pending.Stderr}})
}

// sendOutput converts one line. A watch that stopped inside the line converts
// it again and leaves out what it already sent.
func (s *session) sendOutput(from *stream, line lines.Line) error {
	already, count := from.position.Sent, 0
	return s.converter.Line(providerjson.Value{Reader: from.file, Start: line.Start, End: line.End}, func(output display.Output) error {
		count++
		if count <= already {
			return nil
		}
		from.position.Sent = count
		return s.send(record.Record{Type: record.TypeOutput, Output: &output})
	})
}

func (s *session) sendNative(from *stream, line lines.Line) error {
	for offset := line.Start; offset < line.Next; {
		data := make([]byte, min(record.MaxDataBytes, line.Next-offset))
		if _, err := from.file.ReadAt(data, offset); err != nil {
			return err
		}
		next := offset + int64(len(data))
		from.position.Offset = next
		native := record.Native{Stream: from.name, Offset: offset, Data: data, LineEnd: next == line.Next && line.Next > line.End}
		if err := s.send(record.Record{Type: record.TypeNative, Native: &native}); err != nil {
			return err
		}
		offset = next
	}
	return nil
}

func wait(ctx context.Context, pause time.Duration) error {
	timer := time.NewTimer(pause)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
