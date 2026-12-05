package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

type (
	upgradeBudgetTurn struct {
		command string
		release chan struct{}
	}
	upgradeBudgetGate struct {
		entered   chan upgradeBudgetTurn
		stop      chan struct{}
		once      sync.Once
		entries   atomic.Int32
		completed atomic.Int32
	}
)

func (g *upgradeBudgetGate) observe(event pueue.CommandEvent) {
	command := ""
	if slices.Contains(event.Argv, "--version") {
		command = "version"
	} else if slices.Contains(event.Argv, "status") {
		command = "status"
	}
	if command == "" {
		return
	}
	if event.Stage == "completed" {
		g.completed.Add(1)
		return
	}
	if event.Stage != "entry" || g.entries.Add(1) > 3 {
		return
	}
	turn := upgradeBudgetTurn{command: command, release: make(chan struct{})}
	select {
	case g.entered <- turn:
	case <-g.stop:
		return
	}
	select {
	case <-turn.release:
	case <-g.stop:
	}
}
func (g *upgradeBudgetGate) open() { g.once.Do(func() { close(g.stop) }) }

type upgradeBudgetCall struct {
	result commandResult
	done   chan struct{}
}

func startUpgradeBudgetCall(t *testing.T, g *upgradeBudgetGate, run func() commandResult) *upgradeBudgetCall {
	t.Helper()
	call := &upgradeBudgetCall{done: make(chan struct{})}
	t.Cleanup(func() { g.open(); <-call.done })
	go func() { call.result = run(); close(call.done) }()
	return call
}

func awaitUpgradeBudgetTurn(t *testing.T, g *upgradeBudgetGate, call *upgradeBudgetCall) upgradeBudgetTurn {
	t.Helper()
	select {
	case turn := <-g.entered:
		return turn
	case <-call.done:
		t.Fatalf("observer ended before controlled command: %+v err=%v", call.result.response.SupervisorControl, call.result.err)
	case <-time.After(5 * time.Second):
		t.Fatal("observer never entered controlled command")
	}
	return upgradeBudgetTurn{}
}

func newUpgradeBudgetGate() *upgradeBudgetGate {
	return &upgradeBudgetGate{entered: make(chan upgradeBudgetTurn), stop: make(chan struct{})}
}

func TestUpgradePredecessorCompositeBudgetThroughCLI(t *testing.T) {
	runner := filepath.Join(t.TempDir(), "delegate-run")
	writeRunnerFixture(t, runner, "runner")
	store, deps, owner, op := upgradePredecessorAppFixture(t, runner)
	deps = deps.withCapturedEnvironment()
	before := snapshotMaintenanceStatusRoot(t, store.Root)
	starts := len(owner.daemonWaits())
	synctest.Test(t, func(t *testing.T) {
		gate := newUpgradeBudgetGate()
		deps.SupervisorOptions.ObservationTimeout = time.Second
		deps.SupervisorOptions.Observer = gate.observe
		call := startUpgradeBudgetCall(t, gate, func() commandResult {
			var stdout, stderr bytes.Buffer
			code := Run([]string{"--root", store.Root, "supervisor", "status", "--upgrade-predecessor", op, "--json"}, &stdout, &stderr, deps)
			var response Response
			err := json.Unmarshal(stdout.Bytes(), &response)
			return commandResult{code: code, response: response, err: err}
		})
		for _, expected := range []string{"version", "status", "status"} {
			turn := awaitUpgradeBudgetTurn(t, gate, call)
			if turn.command != expected {
				t.Fatalf("command=%s want=%s", turn.command, expected)
			}
			// Fake time advances only while this owned command is held at entry.
			// Each .4s step fits the 1s command cap; the sequence consumes 1.2s.
			time.Sleep(400 * time.Millisecond)
			close(turn.release)
		}
		<-call.done
		observation := call.result.response.SupervisorControl.Upgrade.PredecessorObservation
		if call.result.err != nil || call.result.code != 0 || observation.Stage != upgradePredecessorCompletedStage || observation.MaintenanceAssessment == nil || observation.MaintenanceAssessment.Readiness != "clear" {
			t.Fatalf("composite observation spent one command cap: result=%+v observation=%+v err=%v", call.result.response.SupervisorControl, observation, call.result.err)
		}
		if gate.entries.Load() != 3 || gate.completed.Load() != 3 || call.result.response.SupervisorControl.NextAction != "stop_and_report" {
			t.Fatal("composite observation changed command count or Stop")
		}
	})
	if len(owner.daemonWaits()) != starts {
		t.Fatal("budget change started a daemon")
	}
	assertUpgradePredecessorRecordsUnchanged(t, store.Root, before)
}

func TestUpgradePredecessorEarlierParentAndChildCapRemainAuthoritative(t *testing.T) {
	for _, earlier := range []bool{false, true} {
		t.Run(map[bool]string{false: "command_cap", true: "parent_deadline"}[earlier], func(t *testing.T) {
			testUpgradePredecessorBound(t, earlier)
		})
	}
}

func testUpgradePredecessorBound(t *testing.T, earlier bool) {
	runner := filepath.Join(t.TempDir(), "delegate-run")
	writeRunnerFixture(t, runner, "runner")
	store, deps, owner, op := upgradePredecessorAppFixture(t, runner)
	before := snapshotMaintenanceStatusRoot(t, store.Root)
	starts := len(owner.daemonWaits())
	synctest.Test(t, func(t *testing.T) {
		gate := newUpgradeBudgetGate()
		deps.SupervisorOptions.ObservationTimeout = time.Second
		deps.SupervisorOptions.Observer = gate.observe
		parent := t.Context()
		cancel := func() {}
		hold := 1200 * time.Millisecond
		if earlier {
			parent, cancel = context.WithTimeout(parent, 200*time.Millisecond)
			hold = 400 * time.Millisecond
		}
		defer cancel()
		call := startUpgradeBudgetCall(t, gate, func() commandResult {
			return supervisorUpgradePredecessor(parent, Arguments{Root: store.Root, SupervisorUpgradePredecessor: op}, deps)
		})
		turn := awaitUpgradeBudgetTurn(t, gate, call)
		if turn.command != "version" {
			t.Fatal("fixture did not enter owned constructor")
		}
		time.Sleep(hold)
		select {
		case <-call.done:
			t.Fatal("observer returned before admitted command joined")
		default:
		}
		close(turn.release)
		<-call.done
		want := pueue.ErrInFlight
		if earlier {
			want = context.DeadlineExceeded
		}
		if call.result.code != 1 || !errors.Is(call.result.err, want) {
			t.Fatalf("lost owning bound %v: code=%d err=%v", want, call.result.code, call.result.err)
		}
		observation := call.result.response.SupervisorControl.Upgrade.PredecessorObservation
		if observation.TransportSource != "" || observation.ProbeReason != "" || observation.MaintenanceAssessment != nil || gate.completed.Load() != 1 {
			t.Fatalf("failed owned command leaked facts or failed join: %+v completed=%d", observation, gate.completed.Load())
		}
	})
	if len(owner.daemonWaits()) != starts {
		t.Fatal("bounded failure started daemon")
	}
	assertUpgradePredecessorRecordsUnchanged(t, store.Root, before)
}
