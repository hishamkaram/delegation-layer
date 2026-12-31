package workerclient

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	guardianprojectfixture "github.com/hishamkaram/delegation-layer/internal/guardian/internal/projectfixture"
	"github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/wiretest"
	guardianwire "github.com/hishamkaram/delegation-layer/internal/guardian/internal/wire"
	guardianlaunchgate "github.com/hishamkaram/delegation-layer/internal/guardian/launchgate"
	guardianlaunchproject "github.com/hishamkaram/delegation-layer/internal/guardian/launchproject"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

type lifetimeWireScope struct {
	mu           sync.Mutex
	configured   int
	observed     int
	terminated   int
	empty        int
	closed       int
	terminateErr error
}

func (s *lifetimeWireScope) Configure(*exec.Cmd) error {
	s.mu.Lock()
	s.configured++
	s.mu.Unlock()
	return nil
}

func (s *lifetimeWireScope) ObserveStarted(pid int) (launchidentity.LaunchRef, error) {
	s.mu.Lock()
	s.observed++
	s.mu.Unlock()
	return launchidentity.NewLaunchRef(pid, "test-start", pid)
}

func (s *lifetimeWireScope) Terminate(context.Context, []launchidentity.LaunchRef) error {
	s.mu.Lock()
	s.terminated++
	err := s.terminateErr
	s.mu.Unlock()
	return err
}

func (s *lifetimeWireScope) EmptyContext(context.Context, []launchidentity.LaunchRef) (bool, error) {
	s.mu.Lock()
	s.empty++
	s.mu.Unlock()
	return true, nil
}

func (s *lifetimeWireScope) Release() error {
	s.mu.Lock()
	s.closed++
	s.mu.Unlock()
	return nil
}

type lifetimeWireExpectation struct {
	kind     string
	sequence uint64
	pid      int
	accepted bool
	code     string
	cause    string
}

type lifetimeWireNoopLaunchGate struct{}

func (lifetimeWireNoopLaunchGate) Started(error) error { return nil }

func (lifetimeWireNoopLaunchGate) Release() error { return nil }

func (lifetimeWireNoopLaunchGate) Abort() error { return nil }

func lifetimeWireNoopLaunchGateFactory(*exec.Cmd, *guardianlaunchproject.ProjectDirectory) (guardianlaunchgate.LaunchGate, error) {
	return lifetimeWireNoopLaunchGate{}, nil
}

func startLifetimeWireServer(t *testing.T, guardianConn net.Conn, taskID string, expected []lifetimeWireExpectation) <-chan error {
	t.Helper()
	serverErr := make(chan error, 1)
	done := make(chan struct{})
	t.Cleanup(func() {
		if err := guardianConn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Error(err)
		}
		select {
		case <-done:
		case <-time.After(hanglimit.Duration):
			t.Error("wire server did not join after connection closure")
		}
	})
	go func() {
		defer close(done)
		codec, err := guardianwire.New(guardianConn)
		if err != nil {
			serverErr <- errors.Join(err, guardianConn.Close())
			return
		}
		defer func() { serverErr <- errors.Join(err, codec.Close()) }()
		for _, want := range expected {
			message, receiveErr := codec.Receive()
			if receiveErr != nil {
				err = errors.Join(err, receiveErr)
				return
			}
			if message.Type != want.kind || message.Sequence != want.sequence || message.PID != want.pid || message.Cause != want.cause || message.TaskID != taskID {
				err = errors.Join(err, task.ErrEvidenceFault)
				return
			}
			if replyErr := codec.Reply(message, want.accepted, want.code); replyErr != nil {
				err = errors.Join(err, replyErr)
				return
			}
		}
	}()
	return serverErr
}

func TestLifetimeWorkerClientProtocolOrder(t *testing.T) {
	workerConn, guardianConn := net.Pipe()
	wiretest.Cleanup(t, workerConn)
	taskID := strings.Repeat("a", 32)
	serverErr := startLifetimeWireServer(t, guardianConn, taskID, []lifetimeWireExpectation{
		{kind: guardianwire.Hello, accepted: true},
		{kind: guardianwire.Begin, sequence: 1, accepted: true},
		{kind: guardianwire.Started, sequence: 1, pid: 123, accepted: true},
		{kind: guardianwire.Finish, sequence: 1, accepted: true},
		{kind: guardianwire.Close, accepted: true},
	})

	scope := &lifetimeWireScope{}
	client, err := NewWorkerClient(workerConn, scope, taskID, time.Now().Add(time.Minute), lifetimeWireNoopLaunchGateFactory)
	if err != nil {
		t.Fatal(err)
	}
	closeClient := ownLifetimeWireClient(t, client)
	cmd := exec.Command("provider")
	if err = client.StartCommand(cmd, func() error {
		cmd.Process = &os.Process{Pid: 123}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = client.FinishCommand(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	if err = client.CloseTask(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = closeClient(); err != nil {
		t.Fatal(err)
	}
	if err = <-serverErr; err != nil {
		t.Fatal(err)
	}
	if scope.configured != 1 || scope.closed != 1 {
		t.Fatalf("scope calls configured=%d closed=%d", scope.configured, scope.closed)
	}
	if scope.observed != 0 || scope.terminated != 0 || scope.empty != 0 {
		t.Fatalf("unexpected cleanup calls observed=%d terminated=%d empty=%d", scope.observed, scope.terminated, scope.empty)
	}
}

func TestLifetimeProjectStartUsesExistingWorkerProtocol(t *testing.T) {
	workerConn, guardianConn := net.Pipe()
	wiretest.Cleanup(t, workerConn)
	taskID := strings.Repeat("6", 32)
	serverErr := startLifetimeWireServer(t, guardianConn, taskID, []lifetimeWireExpectation{
		{kind: guardianwire.Hello, accepted: true},
		{kind: guardianwire.Begin, sequence: 1, accepted: true},
		{kind: guardianwire.Started, sequence: 1, pid: 123, accepted: true},
		{kind: guardianwire.Finish, sequence: 1, accepted: true},
		{kind: guardianwire.Close, accepted: true},
	})
	project := guardianprojectfixture.Directory(t)
	factoryCalls := 0
	factory := func(_ *exec.Cmd, received *guardianlaunchproject.ProjectDirectory) (guardianlaunchgate.LaunchGate, error) {
		factoryCalls++
		if received == nil || received.File != project.File || !reflect.DeepEqual(received.Context, project.Context) {
			return nil, taskfault.ErrIdentityMismatch
		}
		return lifetimeWireNoopLaunchGate{}, nil
	}
	client, err := NewWorkerClient(workerConn, &lifetimeWireScope{}, taskID, time.Now().Add(time.Minute), factory)
	if err != nil {
		t.Fatal(err)
	}
	closeClient := ownLifetimeWireClient(t, client)
	command := exec.Command("unused-protocol-fixture")
	if err = client.StartProjectCommand(command, project.File, project.Context, func() error {
		command.Process = &os.Process{Pid: 123}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(client.FinishCommand(t.Context(), command), client.CloseTask(t.Context()), closeClient()); err != nil {
		t.Fatal(err)
	}
	if err = <-serverErr; err != nil {
		t.Fatal(err)
	}
	if factoryCalls != 1 {
		t.Fatalf("project launch gate calls = %d, want one", factoryCalls)
	}
	if _, err = project.File.Stat(); err != nil {
		t.Fatal("worker protocol closed borrowed project custody:", err)
	}
}

func TestLifetimeWorkerClientDefersStartedReplyFailureUntilAfterWait(t *testing.T) {
	workerConn, guardianConn := net.Pipe()
	wiretest.Cleanup(t, workerConn)
	taskID := strings.Repeat("d", 32)
	serverErr := startLifetimeWireServer(t, guardianConn, taskID, []lifetimeWireExpectation{
		{kind: guardianwire.Hello, accepted: true},
		{kind: guardianwire.Begin, sequence: 1, accepted: true},
		{kind: guardianwire.Started, sequence: 1, pid: 321, code: guardianwire.CodeStarted},
	})

	scope := &lifetimeWireScope{terminateErr: scopeerr.ErrUnverifiableLaunch}
	client, err := NewWorkerClient(workerConn, scope, taskID, time.Now().Add(time.Minute), lifetimeWireNoopLaunchGateFactory)
	if err != nil {
		t.Fatal(err)
	}
	closeClient := ownLifetimeWireClient(t, client)
	cmd := exec.Command("provider")
	if err = client.StartCommand(cmd, func() error {
		cmd.Process = &os.Process{Pid: 321}
		return nil
	}); err != nil {
		t.Fatalf("a started process must remain owned by execution: %v", err)
	}
	if err = client.FinishCommand(t.Context(), cmd); err == nil || !strings.Contains(err.Error(), guardianwire.CodeStarted) {
		t.Fatalf("finish error = %v, want deferred guardian refusal", err)
	} else if errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("already-empty local cleanup retained a stale termination error: %v", err)
	}
	if err = client.CloseTask(t.Context()); err == nil || !strings.Contains(err.Error(), guardianwire.CodeStarted) {
		t.Fatalf("close error = %v, want retained guardian refusal", err)
	}
	if err = closeClient(); err != nil {
		t.Fatal(err)
	}
	if err = <-serverErr; err != nil {
		t.Fatal(err)
	}
	if scope.configured != 1 || scope.closed != 1 {
		t.Fatalf("scope calls configured=%d closed=%d", scope.configured, scope.closed)
	}
	if scope.observed != 1 || scope.terminated != 1 || scope.empty != 1 {
		t.Fatalf("cleanup calls observed=%d terminated=%d empty=%d, want 1/1/1", scope.observed, scope.terminated, scope.empty)
	}
}

func TestLifetimeWorkerClientTreatsAcceptedTerminationAsTerminal(t *testing.T) {
	workerConn, guardianConn := net.Pipe()
	wiretest.Cleanup(t, workerConn)
	taskID := strings.Repeat("e", 32)
	serverErr := startLifetimeWireServer(t, guardianConn, taskID, []lifetimeWireExpectation{
		{kind: guardianwire.Hello, accepted: true},
		{kind: guardianwire.Begin, sequence: 1, accepted: true},
		{kind: guardianwire.Started, sequence: 1, pid: 654, accepted: true},
		{kind: guardianwire.Stop, accepted: true},
	})

	scope := &lifetimeWireScope{}
	client, err := NewWorkerClient(workerConn, scope, taskID, time.Now().Add(time.Minute), lifetimeWireNoopLaunchGateFactory)
	if err != nil {
		t.Fatal(err)
	}
	closeClient := ownLifetimeWireClient(t, client)
	cmd := exec.Command("provider")
	if err = client.StartCommand(cmd, func() error {
		cmd.Process = &os.Process{Pid: 654}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = client.Terminate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = client.FinishCommand(t.Context(), cmd); err != nil {
		t.Fatalf("finish after accepted termination: %v", err)
	}
	if err = client.CloseTask(t.Context()); err != nil {
		t.Fatalf("close after accepted termination: %v", err)
	}
	if err = closeClient(); err != nil {
		t.Fatal(err)
	}
	if err = <-serverErr; err != nil {
		t.Fatal(err)
	}
}

func TestLifetimeWorkerClientTerminationDoesNotWaitForBlockedStart(t *testing.T) {
	workerConn, guardianConn := net.Pipe()
	wiretest.Cleanup(t, workerConn)
	taskID := strings.Repeat("7", 32)
	serverErr := startLifetimeWireServer(t, guardianConn, taskID, []lifetimeWireExpectation{
		{kind: guardianwire.Hello, accepted: true},
		{kind: guardianwire.Begin, sequence: 1, accepted: true},
		{kind: guardianwire.Stop, accepted: true},
	})

	client, err := NewWorkerClient(
		workerConn, &lifetimeWireScope{}, taskID, time.Now().Add(time.Minute),
		lifetimeWireNoopLaunchGateFactory,
	)
	if err != nil {
		t.Fatal(err)
	}
	closeClient := ownLifetimeWireClient(t, client)
	cmd := exec.Command("provider")
	startEntered := make(chan struct{})
	startRelease := make(chan struct{})
	var releaseOnce sync.Once
	releaseStart := func() { releaseOnce.Do(func() { close(startRelease) }) }
	startDone := make(chan error, 1)
	startJoined := make(chan struct{})
	cleanupLifetimeWireWork(t, releaseStart, workerConn, startJoined, "blocked StartCommand")
	go func() {
		defer close(startJoined)
		startDone <- client.StartCommand(cmd, func() error {
			close(startEntered)
			<-startRelease
			cmd.Process = &os.Process{Pid: 777}
			return nil
		})
	}()
	select {
	case <-startEntered:
	case <-time.After(hanglimit.Duration):
		t.Fatal("StartCommand did not enter the native start callback")
	}

	terminateDone := make(chan error, 1)
	terminateJoined := make(chan struct{})
	cleanupLifetimeWireWork(t, releaseStart, workerConn, terminateJoined, "termination")
	go func() { defer close(terminateJoined); terminateDone <- client.Terminate(t.Context()) }()
	select {
	case err = <-terminateDone:
		if err != nil {
			t.Fatalf("terminate while native start was blocked: %v", err)
		}
	case <-time.After(hanglimit.Duration):
		releaseStart()
		<-startDone
		<-terminateDone
		t.Fatal("termination waited for the blocked native start")
	}

	releaseStart()
	if err = <-startDone; err != nil {
		t.Fatalf("started process was not retained for the execution-owned wait: %v", err)
	}
	if err = client.FinishCommand(t.Context(), cmd); err != nil {
		t.Fatalf("finish after termination during start: %v", err)
	}
	if err = client.CloseTask(t.Context()); err != nil {
		t.Fatalf("close after termination during start: %v", err)
	}
	if err = closeClient(); err != nil {
		t.Fatal(err)
	}
	if err = <-serverErr; err != nil {
		t.Fatal(err)
	}
}

func TestLifetimeWorkerClientTerminationUsesIndependentControlDeadline(t *testing.T) {
	workerConn, guardianConn := net.Pipe()
	wiretest.Cleanup(t, workerConn)
	taskID := strings.Repeat("e", 32)
	serverErr := startLifetimeWireServer(t, guardianConn, taskID, []lifetimeWireExpectation{
		{kind: guardianwire.Hello, accepted: true},
		{kind: guardianwire.Stop, accepted: true},
	})

	scope := &lifetimeWireScope{}
	client, err := NewWorkerClient(workerConn, scope, taskID, time.Now().Add(time.Minute), lifetimeWireNoopLaunchGateFactory)
	if err != nil {
		t.Fatal(err)
	}
	closeClient := ownLifetimeWireClient(t, client)
	client.deadline = time.Now().Add(-time.Second)
	if err = client.Terminate(t.Context()); err != nil {
		t.Fatalf("terminate after task deadline: %v", err)
	}
	if err = closeClient(); err != nil {
		t.Fatal(err)
	}
	if err = <-serverErr; err != nil {
		t.Fatal(err)
	}
}

func TestLifetimeWorkerClientNamesTheCauseOfAStop(t *testing.T) {
	for cause, sent := range map[string]string{"budget": "", "output-silence": "output-silence", "recovery": "recovery"} {
		t.Run(cause, func(t *testing.T) {
			workerConn, guardianConn := net.Pipe()
			wiretest.Cleanup(t, workerConn)
			taskID := strings.Repeat("f", 32)
			serverErr := startLifetimeWireServer(t, guardianConn, taskID, []lifetimeWireExpectation{
				{kind: guardianwire.Hello, accepted: true},
				{kind: guardianwire.Stop, accepted: true, cause: sent},
			})
			client, err := NewWorkerClient(workerConn, &lifetimeWireScope{}, taskID, time.Now().Add(time.Minute), lifetimeWireNoopLaunchGateFactory)
			if err != nil {
				t.Fatal(err)
			}
			closeClient := ownLifetimeWireClient(t, client)
			if err = client.TerminateForCause(t.Context(), "requested"); !errors.Is(err, taskfault.ErrInvalidEnum) {
				t.Fatalf("unknown cause error=%v", err)
			}
			if err = client.TerminateForCause(t.Context(), cause); err != nil {
				t.Fatal(err)
			}
			if err = closeClient(); err != nil {
				t.Fatal(err)
			}
			if err = <-serverErr; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestLifetimeWorkerClientFinishHonorsImmutableDeadline(t *testing.T) {
	workerConn, guardianConn := net.Pipe()
	wiretest.Cleanup(t, workerConn)
	taskID := strings.Repeat("8", 32)
	serverErr := startLifetimeWireServer(t, guardianConn, taskID, []lifetimeWireExpectation{
		{kind: guardianwire.Hello, accepted: true},
		{kind: guardianwire.Begin, sequence: 1, accepted: true},
		{kind: guardianwire.Started, sequence: 1, pid: 123, accepted: true},
	})

	scope := &lifetimeWireScope{}
	client, err := NewWorkerClient(workerConn, scope, taskID, time.Now().Add(time.Minute), lifetimeWireNoopLaunchGateFactory)
	if err != nil {
		t.Fatal(err)
	}
	closeClient := ownLifetimeWireClient(t, client)
	cmd := exec.Command("provider")
	if err = client.StartCommand(cmd, func() error {
		cmd.Process = &os.Process{Pid: 123}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	client.deadline = time.Now().Add(-time.Second)
	if err = client.FinishCommand(t.Context(), cmd); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("finish after task deadline = %v, want context deadline exceeded", err)
	}
	if err = closeClient(); err != nil {
		t.Fatal(err)
	}
	if err = <-serverErr; err != nil {
		t.Fatal(err)
	}
}

func TestLifetimeWorkerClientCloseHonorsImmutableDeadline(t *testing.T) {
	workerConn, guardianConn := net.Pipe()
	wiretest.Cleanup(t, workerConn)
	taskID := strings.Repeat("9", 32)
	serverErr := startLifetimeWireServer(t, guardianConn, taskID, []lifetimeWireExpectation{
		{kind: guardianwire.Hello, accepted: true},
	})

	scope := &lifetimeWireScope{}
	client, err := NewWorkerClient(workerConn, scope, taskID, time.Now().Add(time.Minute), lifetimeWireNoopLaunchGateFactory)
	if err != nil {
		t.Fatal(err)
	}
	closeClient := ownLifetimeWireClient(t, client)
	client.deadline = time.Now().Add(-time.Second)
	if err = client.CloseTask(t.Context()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("close after task deadline = %v, want context deadline exceeded", err)
	}
	if err = closeClient(); err != nil {
		t.Fatal(err)
	}
	if err = <-serverErr; err != nil {
		t.Fatal(err)
	}
}

func TestLifetimeWorkerClientBindsHelloToImmutableDeadline(t *testing.T) {
	workerConn, guardianConn := net.Pipe()
	wiretest.Cleanup(t, workerConn)
	deadlineConn := &wiretest.DeadlineConn{Conn: workerConn, First: make(chan time.Time, 1)}
	taskID := strings.Repeat("f", 32)
	serverErr := startLifetimeWireServer(t, guardianConn, taskID, []lifetimeWireExpectation{
		{kind: guardianwire.Hello, accepted: true},
	})
	deadline := time.Now().Add(2 * time.Second)
	scope := &lifetimeWireScope{}
	client, err := NewWorkerClient(deadlineConn, scope, taskID, deadline, lifetimeWireNoopLaunchGateFactory)
	if err != nil {
		t.Fatal(err)
	}
	closeClient := ownLifetimeWireClient(t, client)
	if got := <-deadlineConn.First; !got.Equal(deadline) {
		t.Fatalf("hello deadline = %v, want immutable deadline %v", got, deadline)
	}
	if err = closeClient(); err != nil {
		t.Fatal(err)
	}
	if err = <-serverErr; err != nil {
		t.Fatal(err)
	}
	if scope.closed != 1 {
		t.Fatalf("scope release calls = %d, want 1", scope.closed)
	}
}

func TestLifetimeWorkerClientBindsHelloToLongImmutableDeadline(t *testing.T) {
	workerConn, guardianConn := net.Pipe()
	wiretest.Cleanup(t, workerConn)
	deadlineConn := &wiretest.DeadlineConn{Conn: workerConn, First: make(chan time.Time, 1)}
	taskID := strings.Repeat("0", 32)
	serverErr := startLifetimeWireServer(t, guardianConn, taskID, []lifetimeWireExpectation{
		{kind: guardianwire.Hello, accepted: true},
	})
	taskDeadline := time.Now().Add(2 * time.Minute)
	client, err := NewWorkerClient(
		deadlineConn, &lifetimeWireScope{}, taskID, taskDeadline,
		lifetimeWireNoopLaunchGateFactory,
	)
	if err != nil {
		t.Fatal(err)
	}
	closeClient := ownLifetimeWireClient(t, client)
	got := <-deadlineConn.First
	if !got.Equal(taskDeadline) {
		t.Fatalf("hello deadline = %v, want immutable task deadline %v", got, taskDeadline)
	}
	if err = closeClient(); err != nil {
		t.Fatal(err)
	}
	if err = <-serverErr; err != nil {
		t.Fatal(err)
	}
}

func TestLifetimeWorkerClientBindsFinishToImmutableDeadline(t *testing.T) {
	workerConn, guardianConn := net.Pipe()
	wiretest.Cleanup(t, workerConn)
	deadlineConn := &wiretest.HistoryConn{Conn: workerConn}
	taskID := strings.Repeat("1", 32)
	serverErr := startLifetimeWireServer(t, guardianConn, taskID, []lifetimeWireExpectation{
		{kind: guardianwire.Hello, accepted: true},
		{kind: guardianwire.Begin, sequence: 1, accepted: true},
		{kind: guardianwire.Started, sequence: 1, pid: 456, accepted: true},
		{kind: guardianwire.Finish, sequence: 1, accepted: true},
	})
	taskDeadline := time.Now().Add(2 * time.Minute)
	client, err := NewWorkerClient(
		deadlineConn, &lifetimeWireScope{}, taskID, taskDeadline,
		lifetimeWireNoopLaunchGateFactory,
	)
	if err != nil {
		t.Fatal(err)
	}
	closeClient := ownLifetimeWireClient(t, client)
	cmd := exec.Command("provider")
	if err = client.StartCommand(cmd, func() error {
		cmd.Process = &os.Process{Pid: 456}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = client.FinishCommand(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	deadlines := deadlineConn.Snapshot()
	if len(deadlines) != 4 {
		t.Fatalf("work transition deadlines = %d, want hello, begin, started, finish", len(deadlines))
	}
	for index, got := range deadlines {
		if !got.Equal(taskDeadline) {
			t.Fatalf("work transition %d deadline = %v, want immutable task deadline %v", index, got, taskDeadline)
		}
	}
	if err = closeClient(); err != nil {
		t.Fatal(err)
	}
	if err = <-serverErr; err != nil {
		t.Fatal(err)
	}
}

func TestLifetimeWorkerClientBindsCloseToImmutableDeadline(t *testing.T) {
	workerConn, guardianConn := net.Pipe()
	wiretest.Cleanup(t, workerConn)
	deadlineConn := &wiretest.HistoryConn{Conn: workerConn}
	taskID := strings.Repeat("2", 32)
	serverErr := startLifetimeWireServer(t, guardianConn, taskID, []lifetimeWireExpectation{
		{kind: guardianwire.Hello, accepted: true},
		{kind: guardianwire.Close, accepted: true},
	})
	taskDeadline := time.Now().Add(2 * time.Minute)
	client, err := NewWorkerClient(
		deadlineConn, &lifetimeWireScope{}, taskID, taskDeadline,
		lifetimeWireNoopLaunchGateFactory,
	)
	if err != nil {
		t.Fatal(err)
	}
	closeClient := ownLifetimeWireClient(t, client)
	if err = client.CloseTask(t.Context()); err != nil {
		t.Fatal(err)
	}
	deadlines := deadlineConn.Snapshot()
	if len(deadlines) != 2 {
		t.Fatalf("close transition deadlines = %d, want hello and close", len(deadlines))
	}
	for index, got := range deadlines {
		if !got.Equal(taskDeadline) {
			t.Fatalf("close transition %d deadline = %v, want immutable task deadline %v", index, got, taskDeadline)
		}
	}
	if err = closeClient(); err != nil {
		t.Fatal(err)
	}
	if err = <-serverErr; err != nil {
		t.Fatal(err)
	}
}
