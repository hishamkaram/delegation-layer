package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/host/internal/interrupt"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/host/internal/shutdown"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"golang.org/x/sys/unix"
)

func TestMain(m *testing.M)                    { os.Exit(goroutinecheck.Run(m)) }
func TestGoroutineCheckInstalled(t *testing.T) { goroutinecheck.VerifyInstalled(t) }

func closing(t *testing.T) *session.Tracker {
	t.Helper()
	tracker := session.New(t.Context())
	tracker.Stop()
	return tracker
}

func terminalInputError() error {
	return &os.PathError{Op: "read", Path: os.Stdin.Name(), Err: syscall.EIO}
}

func TestEndingPreservesReceivedHangupAcrossTerminalReadError(t *testing.T) {
	var output bytes.Buffer
	closed := false
	options := Options{Input: os.Stdin, Error: &output, Close: func() error { closed = true; return nil }}
	runErr := fmt.Errorf("%w: %w", tea.ErrProgramKilled, terminalInputError())
	if ending := finish(options, closing(t), Leaving{}, runErr, shutdown.Evidence{Signal: syscall.SIGHUP}); ending != (Ending{Signal: 129}) || output.Len() != 0 || !closed {
		t.Fatalf("terminal hangup lost its actual signal: %+v closed %t diagnostic %q", ending, closed, output.String())
	}
}

func TestEndingKeepsIndependentTerminalFailures(t *testing.T) {
	for _, fixture := range []struct {
		name   string
		signal os.Signal
		err    error
	}{
		{name: "no observed signal", err: fmt.Errorf("%w: %w", tea.ErrProgramKilled, terminalInputError())},
		{name: "different signal", signal: syscall.SIGTERM, err: terminalInputError()},
		{name: "unrelated fault", signal: syscall.SIGHUP, err: errors.New("unrelated renderer fault")},
		{name: "joined independent fault", signal: syscall.SIGHUP, err: errors.Join(tea.ErrProgramKilled, terminalInputError(), errors.New("independent failure"))},
		{name: "joined input fault", signal: syscall.SIGHUP, err: &os.PathError{Op: "read", Path: os.Stdin.Name(), Err: errors.Join(syscall.EIO, errors.New("independent read failure"))}},
		{name: "different operation", signal: syscall.SIGHUP, err: &os.PathError{Op: "write", Path: os.Stdin.Name(), Err: syscall.EIO}},
		{name: "different input", signal: syscall.SIGHUP, err: &os.PathError{Op: "read", Path: "/another-input", Err: syscall.EIO}},
		{name: "killed without input error", signal: syscall.SIGHUP, err: tea.ErrProgramKilled},
		{name: "interrupted with independent fault", err: errors.Join(tea.ErrInterrupted, errors.New("independent I/O failure"))},
		{name: "hangup interrupted with independent fault", signal: syscall.SIGHUP, err: errors.Join(tea.ErrInterrupted, errors.New("independent I/O failure"))},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			var output bytes.Buffer
			if ending := finish(Options{Input: os.Stdin, Error: &output}, closing(t), Leaving{}, fixture.err, shutdown.Evidence{Signal: fixture.signal}); !ending.Fault || output.Len() == 0 {
				t.Fatalf("independent failure was hidden: %+v diagnostic %q", ending, output.String())
			}
		})
	}
}

func TestEndingPreservesPureWrappedInterruption(t *testing.T) {
	var output bytes.Buffer
	err := fmt.Errorf("wrapped interruption: %w", tea.ErrInterrupted)
	if ending := finish(Options{Error: &output}, closing(t), Leaving{}, err, shutdown.Evidence{}); ending != (Ending{}) || output.Len() == 0 {
		t.Fatalf("pure interruption became a fault: %+v diagnostic %q", ending, output.String())
	}
}

func TestEndingUsesVerifiedTerminalHangupWithoutLosingSignalPriority(t *testing.T) {
	for _, fixture := range []struct {
		name     string
		evidence shutdown.Evidence
		want     int
	}{
		{name: "native hangup without notification", evidence: shutdown.Evidence{InputHangup: true}, want: 129},
		{name: "terminate priority", evidence: shutdown.Evidence{Signal: syscall.SIGTERM, InputHangup: true}, want: 143},
		{name: "interrupt priority", evidence: shutdown.Evidence{Signal: os.Interrupt, InputHangup: true}, want: 130},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			var output bytes.Buffer
			err := fmt.Errorf("%w: %w", tea.ErrProgramKilled, terminalInputError())
			if ending := finish(Options{Input: os.Stdin, Error: &output}, closing(t), Leaving{}, err, fixture.evidence); ending != (Ending{Signal: fixture.want}) || output.Len() != 0 {
				t.Fatalf("verified terminal loss or actual signal priority lost: %+v, want %d; diagnostic %q", ending, fixture.want, output.String())
			}
		})
	}
}

func TestForcedChoiceIsReportedBesideTheSignal(t *testing.T) {
	ending := finish(Options{Error: &bytes.Buffer{}}, closing(t), Leaving{Forced: true}, nil, shutdown.Evidence{Signal: syscall.SIGTERM})
	if ending != (Ending{Signal: 143, Forced: true}) {
		t.Fatalf("got %+v", ending)
	}
}

func TestShutdownJoinsCancelledObservationBeforeClosingItsSource(t *testing.T) {
	tracker := session.New(t.Context())
	readDone := make(chan struct{})
	if _, err := tracker.Start(session.Read, session.Reference{Description: "passive task view"}, func(ctx context.Context) error {
		<-ctx.Done()
		close(readDone)
		return ctx.Err()
	}, nil); err != nil {
		t.Fatal(err)
	}
	tracker.Stop()
	var output bytes.Buffer
	ending := finish(Options{Error: &output, Close: func() error {
		select {
		case <-readDone:
			return nil
		default:
			return errors.New("source closed before the observation joined")
		}
	}}, tracker, Leaving{}, nil, shutdown.Evidence{})
	if ending != (Ending{}) || output.Len() != 0 {
		t.Fatalf("cancelled observation misreported: %+v output %q", ending, output.String())
	}
}

func TestFinishedEffectIsReportedOnceWithItsWarning(t *testing.T) {
	tracker := session.New(t.Context())
	reference := session.Reference{Description: "Dispatch task=task-id", Command: []string{"delegate", "status", "task-id"}}
	if _, err := tracker.StartEffect(reference, func(context.Context) session.Disposition {
		return session.Disposition{Err: errors.New("cleanup failed"), RestartRequired: true}
	}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-tracker.Changed():
	case <-time.After(hanglimit.Duration):
		t.Fatal("effect never settled")
	}
	tracker.Stop()
	var output bytes.Buffer
	closed := false
	ending := finish(Options{Error: &output, Close: func() error { closed = true; return nil }}, tracker, Leaving{Forced: true}, nil, shutdown.Evidence{})
	if ending != (Ending{Forced: true, Failed: 1}) || !closed {
		t.Fatalf("settled operation did not close cleanly: %+v closed %t", ending, closed)
	}
	for _, required := range []string{"Operation returned while closing: Dispatch task=task-id", "'delegate' 'status' 'task-id'", "Operation error: cleanup failed", "Restart required:"} {
		if strings.Count(output.String(), required) != 1 {
			t.Fatalf("disposition lost or repeated %q: %s", required, output.String())
		}
	}
	if strings.Contains(output.String(), "Unresolved:") || len(tracker.Snapshot().Completed) != 0 {
		t.Fatal("completed effect remained unresolved or unacknowledged")
	}
}

func TestUnfinishedEffectKeepsItsSourceOpen(t *testing.T) {
	tracker := session.New(t.Context())
	release, settled := make(chan struct{}), make(chan struct{})
	if _, err := tracker.Start(session.Effect, session.Reference{Description: "Dispatch task=task-id"}, func(context.Context) error { <-release; return nil }, func(uint64, error) { close(settled) }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { close(release); <-settled })
	tracker.Stop()
	var output bytes.Buffer
	ending := finish(Options{Error: &output, Close: func() error { t.Error("closed under a running operation"); return nil }}, tracker, Leaving{Forced: true}, nil, shutdown.Evidence{})
	if ending != (Ending{Forced: true, Pending: 1}) || !strings.Contains(output.String(), "Unresolved: Dispatch task=task-id") {
		t.Fatalf("got %+v output %q", ending, output.String())
	}
}

func TestEndingKeepsFaultsBesideNativeHangup(t *testing.T) {
	for _, fixture := range []struct {
		name string
		err  error
		poll error
	}{
		{name: "independent joined fault", err: errors.Join(terminalInputError(), errors.New("unrelated terminal failure"))},
		{name: "poll failure", err: terminalInputError(), poll: unix.EBADF},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			var output bytes.Buffer
			evidence := shutdown.Evidence{Signal: syscall.SIGHUP, InputHangup: true, ObservationError: fixture.poll}
			if ending := finish(Options{Input: os.Stdin, Error: &output}, closing(t), Leaving{}, fixture.err, evidence); !ending.Fault || output.Len() == 0 {
				t.Fatalf("independent failure was hidden by native hangup: %+v diagnostic %q", ending, output.String())
			}
		})
	}
}

func TestRepeatedSignalsRetainLatestForceExitCode(t *testing.T) {
	for _, fixture := range []struct {
		name   string
		values []os.Signal
		want   int
	}{
		{name: "hangup then terminate", values: []os.Signal{syscall.SIGHUP, syscall.SIGTERM}, want: 143},
		{name: "terminate then hangup", values: []os.Signal{syscall.SIGTERM, syscall.SIGHUP}, want: 129},
		{name: "interrupt", values: []os.Signal{os.Interrupt}, want: 130},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			signals := make(chan os.Signal, len(fixture.values))
			for _, value := range fixture.values {
				signals <- value
			}
			done := make(chan struct{})
			close(done)
			joined := make(chan os.Signal, 1)
			interrupt.Watch(signals, done, joined, func(bool) {})
			var output bytes.Buffer
			if ending := finish(Options{Error: &output}, closing(t), Leaving{}, nil, shutdown.Evidence{Signal: <-joined}); ending != (Ending{Signal: fixture.want}) || output.Len() != 0 {
				t.Fatalf("repeat signal precedence changed: %+v, want %d; diagnostic %q", ending, fixture.want, output.String())
			}
		})
	}
}

// A terminal that breaks ends the screen before it could wait for its last save.
func TestTheEndWaitsForTheLastSaveUnlessThePersonForcesIt(t *testing.T) {
	for _, forced := range []bool{false, true} {
		tracker := session.New(t.Context())
		release, settled := make(chan struct{}), make(chan struct{})
		if _, err := tracker.StartEffect(session.Reference{Description: "keeping text"}, func(context.Context) session.Disposition {
			<-release
			return session.Disposition{Routine: true}
		}, func(uint64, error) { close(settled) }); err != nil {
			t.Fatal(err)
		}
		tracker.Stop()
		ended := make(chan Ending, 1)
		var output bytes.Buffer
		go func() {
			ended <- finish(Options{Error: &output}, tracker, Leaving{Forced: forced}, nil, shutdown.Evidence{})
		}()
		var ending Ending
		if forced {
			ending = <-ended
			close(release)
		} else {
			select {
			case ending = <-ended:
				t.Fatalf("it did not wait: %+v", ending)
			case <-time.After(20 * time.Millisecond):
			}
			close(release)
			ending = <-ended
		}
		<-settled
		if want := map[bool]Ending{false: {}, true: {Forced: true, Pending: 1}}[forced]; ending != want {
			t.Fatalf("forced %t: %+v, want %+v; %s", forced, ending, want, output.String())
		}
	}
}
