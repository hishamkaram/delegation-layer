package workbench

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/tui/workbench/internal/interrupt"
	"github.com/hishamkaram/delegation-layer/internal/tui/workbench/internal/shutdown"
	"golang.org/x/sys/unix"
)

func terminalInputError() error {
	return &os.PathError{Op: "read", Path: os.Stdin.Name(), Err: syscall.EIO}
}

func TestFinishRunPreservesReceivedHangupAcrossTerminalReadError(t *testing.T) {
	for _, modelCode := range []int{0, 129} {
		t.Run(fmt.Sprintf("model-code-%d", modelCode), func(t *testing.T) {
			m := fixtureModel(t)
			m.exitCode = modelCode
			var output bytes.Buffer
			closed := false
			options := Options{Input: os.Stdin, Error: &output, Close: func() error { closed = true; return nil }}
			runErr := fmt.Errorf("%w: %w", tea.ErrProgramKilled, terminalInputError())
			if code := finishRun(options, m, m.tracker, runErr, shutdown.Evidence{Signal: syscall.SIGHUP}); code != 129 || output.Len() != 0 || !closed {
				t.Fatalf("terminal hangup lost its actual signal: code%d closed%t diagnostic%q", code, closed, output.String())
			}
		})
	}
}

func TestFinishRunKeepsIndependentTerminalFailures(t *testing.T) {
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
			m := fixtureModel(t)
			var output bytes.Buffer
			if code := finishRun(Options{Input: os.Stdin, Error: &output}, m, m.tracker, fixture.err, shutdown.Evidence{Signal: fixture.signal}); code != 1 || output.Len() == 0 {
				t.Fatalf("independent failure was hidden: code%d diagnostic%q", code, output.String())
			}
		})
	}
}

func TestFinishRunPreservesPureWrappedInterruption(t *testing.T) {
	for _, code := range []int{0, 129} {
		m := fixtureModel(t)
		m.exitCode = code
		var output bytes.Buffer
		err := fmt.Errorf("wrapped interruption: %w", tea.ErrInterrupted)
		if got := finishRun(Options{Error: &output}, m, m.tracker, err, shutdown.Evidence{}); got != code || output.Len() == 0 {
			t.Fatalf("pure interruption behavior changed: code%d want%d diagnostic%q", got, code, output.String())
		}
	}
}

func TestFinishRunUsesVerifiedTerminalHangupWithoutLosingSignalPriority(t *testing.T) {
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
			m := fixtureModel(t)
			var output bytes.Buffer
			err := fmt.Errorf("%w: %w", tea.ErrProgramKilled, terminalInputError())
			if code := finishRun(Options{Input: os.Stdin, Error: &output}, m, m.tracker, err, fixture.evidence); code != fixture.want || output.Len() != 0 {
				t.Fatalf("verified terminal loss or actual signal priority lost: code%d want%d diagnostic%q", code, fixture.want, output.String())
			}
		})
	}
}

func TestExplicitForceExitKeepsUserChoiceAfterSignal(t *testing.T) {
	for _, fixture := range []struct {
		name     string
		evidence shutdown.Evidence
		err      error
		want     int
	}{
		{name: "terminate", evidence: shutdown.Evidence{Signal: syscall.SIGTERM}, want: 3},
		{name: "hangup", evidence: shutdown.Evidence{Signal: syscall.SIGHUP}, want: 3},
		{name: "native hangup", evidence: shutdown.Evidence{InputHangup: true}, err: terminalInputError(), want: 3},
		{name: "independent fault", evidence: shutdown.Evidence{Signal: syscall.SIGHUP}, err: errors.New("independent failure"), want: 1},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			code, err := fixture.evidence.ExitDecision(3, fixture.err, os.Stdin)
			if code != fixture.want {
				t.Fatalf("explicit user force choice lost: code%d want%d err%v", code, fixture.want, err)
			}
		})
	}
}

func TestFinishRunKeepsFaultsBesideNativeHangup(t *testing.T) {
	for _, fixture := range []struct {
		name string
		err  error
		poll error
	}{
		{name: "independent joined fault", err: errors.Join(terminalInputError(), errors.New("unrelated terminal failure"))},
		{name: "poll failure", err: terminalInputError(), poll: unix.EBADF},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			m := fixtureModel(t)
			var output bytes.Buffer
			evidence := shutdown.Evidence{Signal: syscall.SIGHUP, InputHangup: true, ObservationError: fixture.poll}
			if code := finishRun(Options{Input: os.Stdin, Error: &output}, m, m.tracker, fixture.err, evidence); code != 1 || output.Len() == 0 {
				t.Fatalf("independent failure was hidden by native hangup: code%d diagnostic%q", code, output.String())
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
			interrupt.Watch(signals, done, joined, func(tea.Msg) {})
			m := fixtureModel(t)
			var output bytes.Buffer
			if code := finishRun(Options{Error: &output}, m, m.tracker, nil, shutdown.Evidence{Signal: <-joined}); code != fixture.want || output.Len() != 0 {
				t.Fatalf("repeat signal precedence changed: code%d want%d diagnostic%q", code, fixture.want, output.String())
			}
		})
	}
}
