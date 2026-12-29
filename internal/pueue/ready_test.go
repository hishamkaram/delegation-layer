package pueue

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/installedpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestReadyAcceptsAdditiveQueueSchema(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	if err := os.WriteFile(fake.statusPath, []byte(`{"tasks":{},"groups":{},"future":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := fake.client.Ready(context.Background()); err != nil {
		t.Fatalf("additive supervisor status was rejected: %v", err)
	}
}

func TestReadyRevalidatesBindingBeforeStatus(t *testing.T) {
	fake := newFakeSupervisor(t, "ok")
	data, err := os.ReadFile(fake.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fake.configPath, append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := fake.client.Ready(context.Background()); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("Ready accepted a changed binding: %v", err)
	}
}

func TestReachableFailsClosedWhenStatusFailsOnLiveEndpoint(t *testing.T) {
	fake := newFakeSupervisor(t, "normal")
	socketPath := filepath.Join(filepath.Dir(fake.configPath), "socket")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := listener.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		if removeErr := os.Remove(socketPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			t.Error(removeErr)
		}
	})
	fake.environment = append(fake.environment, "FAKE_READY="+filepath.Join(filepath.Dir(fake.configPath), "missing-ready"))
	fake.client.options.Environment = fake.environment
	ready, err := fake.client.Reachable(context.Background())
	if ready {
		t.Fatal("reachable reported a failed status as ready")
	}
	if !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("failed status on a live endpoint was treated as absence: %v", err)
	}
}

func TestWaitUnavailableFailsClosedOnBindingError(t *testing.T) {
	fake := newFakeSupervisor(t, "normal")
	fake.client.runtimeBinding.Endpoint = "tcp:invalid"
	ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancel()

	err := fake.client.WaitUnavailable(ctx)
	if !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("WaitUnavailable did not report the binding error: %v", err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("WaitUnavailable retried a non-recoverable binding error until its deadline: %v", err)
	}
}

func TestWaitUnavailableDoesNotTreatRefusedSocketAsAbsent(t *testing.T) {
	fake := newFakeSupervisor(t, "normal")
	socketPath := filepath.Join(filepath.Dir(fake.configPath), "stopped.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	unixListener, ok := listener.(*net.UnixListener)
	if !ok {
		t.Fatalf("listener type = %T, want *net.UnixListener", listener)
	}
	unixListener.SetUnlinkOnClose(false)
	if err = listener.Close(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if removeErr := os.Remove(socketPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			t.Error(removeErr)
		}
	})
	fake.client.runtimeBinding.Endpoint = "unix:" + socketPath
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	err = fake.client.WaitUnavailable(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("WaitUnavailable treated a refused socket as absent: %v", err)
	}
}

func TestWaitUnavailableRemovesStateRootedStaleSocketAfterDaemonExit(t *testing.T) {
	fixture := supervisorfixture.New(t)
	client, err := BindPrivate(context.Background(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout})
	if err != nil {
		t.Fatal(err)
	}
	socketPath := strings.TrimPrefix(client.runtimeBinding.Endpoint, "unix:")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	unixListener, ok := listener.(*net.UnixListener)
	if !ok {
		t.Fatalf("listener type = %T, want *net.UnixListener", listener)
	}
	unixListener.SetUnlinkOnClose(false)
	if err = listener.Close(); err != nil {
		t.Fatal(err)
	}
	pidPath := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "run", "pueue.pid")
	if err = os.WriteFile(pidPath, []byte("99999999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = client.WaitUnavailable(context.Background()); err != nil {
		t.Fatalf("stale private socket was not recovered: %v", err)
	}
	if _, err = os.Lstat(socketPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale private socket remained after recovery: %v", err)
	}
}

func TestWaitUnavailableWaitsForPrivateDaemonProcessExit(t *testing.T) {
	fixture := supervisorfixture.New(t)
	client, err := BindPrivate(context.Background(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}

	process, daemonPath, finishProcess := startBlockingProcess(t)
	client.runtimeBinding.DaemonExecutable = daemonPath

	pidPath := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "run", "pueue.pid")
	if err = os.WriteFile(pidPath, []byte(strconv.Itoa(process.Process.Pid)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	client.runtimeBinding.Endpoint = "unix:" + filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "missing.sock")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	err = client.WaitUnavailable(ctx)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("WaitUnavailable ignored a live private daemon process: %v", err)
	}

	if err = finishProcess(); err != nil {
		t.Fatal(err)
	}
	if err = client.WaitUnavailable(context.Background()); err != nil {
		t.Fatalf("WaitUnavailable did not complete after endpoint and process exit: %v", err)
	}
}

// startBlockingProcess starts one cat child that blocks on a test-owned pipe.
// All fallible lookup work precedes Start, and cleanup is registered directly
// after Start. The finisher runs once: it closes both pipe ends, always joins
// the child, and returns every close and wait error. A repeated call returns
// nil because the first caller already received the result.
func startBlockingProcess(t *testing.T) (*exec.Cmd, string, func() error) {
	t.Helper()
	catPath, err := exec.LookPath("cat")
	if err != nil {
		t.Fatal(err)
	}
	daemonPath, err := installedpath.Canonical(catPath)
	if err != nil {
		t.Fatal(err)
	}
	processInput, processOutput, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	process := exec.Command(catPath)
	process.Stdin = processInput
	if err = process.Start(); err != nil {
		if closeErr := processOutput.Close(); closeErr != nil {
			t.Logf("close process output: %v", closeErr)
		}
		if closeErr := processInput.Close(); closeErr != nil {
			t.Logf("close process input: %v", closeErr)
		}
		t.Fatal(err)
	}
	finished := false
	finish := func() error {
		if finished {
			return nil
		}
		finished = true
		// Closing the write end first gives cat EOF, so Wait completes.
		return errors.Join(processOutput.Close(), processInput.Close(), process.Wait())
	}
	t.Cleanup(func() {
		if cleanupErr := finish(); cleanupErr != nil {
			t.Errorf("finish blocking process: %v", cleanupErr)
		}
	})
	return process, daemonPath, finish
}

func TestBindPrivateFailsClosedWhenIncompatibleEndpointIsLive(t *testing.T) {
	fixture := supervisorfixture.New(t)
	socketPath := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "run", "pueue.sock")
	if err := os.MkdirAll(filepath.Dir(socketPath), 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := listener.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		if removeErr := os.Remove(socketPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			t.Error(removeErr)
		}
	})
	if _, err := BindPrivate(context.Background(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout}); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("private bootstrap accepted an incompatible live endpoint: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "daemon-started")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("private bootstrap started a replacement daemon for a live incompatible endpoint: %v", err)
	}
}

func TestBindPrivateHandlesLargeActiveQueueWithoutCleanup(t *testing.T) {
	fixture := supervisorfixture.New(t)
	// This proves row capacity, not a wall-clock SLA under race instrumentation.
	client, err := BindPrivate(t.Context(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, Options{
		PrivateGenerationGuard:      allowPrivateGenerationForTest{},
		DaemonStartGuard:            allowDaemonStartForTest{},
		ObservationTimeout:          30 * time.Second,
		SuccessfulCleanupAuthorizer: allowSuccessfulCleanupForTest,
	})
	if err != nil {
		t.Fatal(err)
	}
	writeLargePrivateQueue(t, fixture.StateRoot, false)
	if err = client.Ready(context.Background()); err != nil {
		t.Fatalf("200 active rows failed readiness: %v", err)
	}
	snapshot, err := client.Snapshot(context.Background())
	if err != nil || len(snapshot.Jobs) != 200 {
		t.Fatalf("large queue lost rows: count=%d err=%v", len(snapshot.Jobs), err)
	}
}

func TestPrivateCleanupRemovesOnlyAuthorizedTerminalRows(t *testing.T) {
	fixture := supervisorfixture.New(t)
	client := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	var removeCommands atomic.Int64
	client.options.Observer = func(event protocol.CommandEvent) {
		if event.Stage == "entry" && strings.Contains("\x00"+strings.Join(event.Argv, "\x00")+"\x00", "\x00remove\x00") {
			removeCommands.Add(1)
		}
	}
	writeLargePrivateQueue(t, fixture.StateRoot, true)
	base := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	if err := os.WriteFile(filepath.Join(base, "test-record-kill"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WithBootstrapLock(context.Background(), fixture.StateRoot, func() error { return client.cleanSuccessfulTasks(context.Background()) }); err != nil {
		t.Fatal(err)
	}
	removed := strings.Fields(string(fixturefiles.Read(t, filepath.Join(base, "test-kill-task-id"))))
	want := make([]string, 199)
	for id := range want {
		want[id] = strconv.Itoa(id)
	}
	slices.Sort(removed)
	slices.Sort(want)
	if !slices.Equal(removed, want) {
		t.Fatalf("removed rows=%v, want each terminal ID 0..198 exactly once", removed)
	}
	if got := removeCommands.Load(); got != 1 {
		t.Fatalf("cleanup issued %d remove commands, want one batch", got)
	}
	if _, err := os.Stat(filepath.Join(base, "test-status.json")); err != nil {
		t.Fatalf("cleanup issued broad clean: %v", err)
	}
}

func TestPrivateCleanupFailsClosedWithoutApplicationAuthorizer(t *testing.T) {
	fixture := supervisorfixture.New(t)
	client := bindPrivateSetupForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: DefaultObservationTimeout})
	if err := client.cleanSuccessfulTasks(context.Background()); !errors.Is(err, ErrCleanupAuthorization) {
		t.Fatalf("cleanup without authorizer: %v", err)
	}
}

func writeLargePrivateQueue(t *testing.T, stateRoot string, completed bool) {
	t.Helper()
	rows := make(map[string]any)
	for id := range 200 {
		state := map[string]any{"Running": map[string]any{"enqueued_at": queuefixture.StatusTime, "start": queuefixture.StatusTime}}
		if completed && id < 199 {
			state = map[string]any{"Done": map[string]any{"enqueued_at": queuefixture.StatusTime, "start": queuefixture.StatusTime, "end": queuefixture.StatusTime, "result": "Success"}}
		}
		row := queuefixture.StatusJob(int64(id), "delegate:"+strings.Repeat("a", 32)+":"+fmt.Sprintf("%032x", id), state)
		row["envs"] = map[string]string{"PATH": strings.Repeat("x", 6000)}
		rows[strconv.Itoa(id)] = row
	}
	data := queuefixture.StatusPayload(t, rows, map[string]any{"default": map[string]any{"status": "Running", "parallel_tasks": 0}})
	if len(data) <= protocol.MaxControlBytes {
		t.Fatal("large fixture did not exceed old whole-queue limit")
	}
	if err := os.WriteFile(filepath.Join(stateRoot, privatepath.SupervisorDirectory, "test-status.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}
