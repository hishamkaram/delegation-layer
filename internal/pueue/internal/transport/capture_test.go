package transport_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/transporttest"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestStatusCaptureStreamsLargeQueueThroughNaturalWait(t *testing.T) {
	data, want := queuefixture.LargeQueue(t, 0)
	if len(data) <= protocol.MaxControlBytes {
		t.Fatalf("large status fixture has only %d bytes", len(data))
	}
	executable := testsupport.FiniteExecutable(t, "cat \"$1\"\nprintf 'status-complete\\n' >&2")
	cmd := exec.Command(executable, queuefixture.PayloadFile(t, data))
	var events []protocol.CommandEvent
	pending := transport.StartOwnedCaptured(cmd, "large-status", func(event protocol.CommandEvent) {
		events = append(events, event)
	}, testsupport.FixtureVersion, nil)
	result := statusCaptureTestWait(t, pending)
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	statusCaptureTestExited(t, result, 0)
	statusCaptureTestSnapshot(t, result, want, "status-complete\n")
	statusCaptureTestEvents(t, events, "large-status", cmd.Args, result)
}

func TestStatusCaptureFinishesSingleObjectFixtureAfterNaturalExit(t *testing.T) {
	data := queuefixture.StatusPayload(t, map[string]any{}, map[string]any{
		"default": map[string]any{"status": "Running", "parallel_tasks": 0},
	})
	executable := testsupport.FiniteExecutable(t, "cat \"$1\"")
	pending := transport.StartOwnedCaptured(
		exec.Command(executable, queuefixture.PayloadFile(t, data)),
		"single-status",
		nil,
		testsupport.FixtureVersion,
		nil)
	result := statusCaptureTestWait(t, pending)
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	statusCaptureTestExited(t, result, 0)
	statusCaptureTestSnapshot(t, result, queuestatus.QueueSnapshot{Groups: map[string]queuestatus.Group{
		"default": {Status: "Running", ParallelTasks: 0},
	}}, "")
}

func TestStatusCaptureDrainsParserFailureToNaturalExit(t *testing.T) {
	// The suffix exceeds a child pipe's capacity. A parser that closes or
	// abandons stdout prevents the fixture from writing its completion marker.
	padding := strings.Repeat("x", 3*protocol.MaxControlBytes)
	for _, tc := range []struct {
		name     string
		data     string
		wantErr  error
		exitCode int
	}{
		{name: "malformed status", data: "null\n" + padding, wantErr: protocol.ErrUnknown},
		{
			name:     "oversized record and nonzero exit",
			data:     `{"tasks":{},"groups":{},"future":"` + padding + `"}`,
			wantErr:  protocol.ErrControlLimit,
			exitCode: 7,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			executable := testsupport.FiniteExecutable(t, "cat \"$1\"\nprintf 'drained' >\"$2\"\nprintf 'drained\\n' >&2\nexit \"$3\"")
			marker := filepath.Join(t.TempDir(), "completed")
			cmd := exec.Command(executable, queuefixture.PayloadFile(t, []byte(tc.data)), marker, strconv.Itoa(tc.exitCode))
			pending := transport.StartOwnedCaptured(cmd, "drain-status", nil, testsupport.FixtureVersion, nil)
			result := statusCaptureTestWait(t, pending)
			statusCaptureTestExited(t, result, tc.exitCode)
			if !errors.Is(result.Err, tc.wantErr) {
				t.Fatalf("capture error = %v, want %v", result.Err, tc.wantErr)
			}
			var exitErr *exec.ExitError
			if errors.As(result.Err, &exitErr) != (tc.exitCode != 0) {
				t.Fatalf("Wait error was not preserved: %v", result.Err)
			}
			statusCaptureTestSnapshot(t, result, queuestatus.QueueSnapshot{}, "drained\n")
			completed, err := os.ReadFile(marker)
			if err != nil || string(completed) != "drained" {
				t.Fatalf("fixture did not finish writing stdout: marker=%q err=%v", completed, err)
			}
		})
	}
}

func TestStatusCaptureStartFailureFinishesCapture(t *testing.T) {
	cmd := exec.Command(filepath.Join(t.TempDir(), "missing-supervisor"))
	var events []protocol.CommandEvent
	pending := transport.StartOwnedCaptured(cmd, "failed-start", func(event protocol.CommandEvent) {
		events = append(events, event)
	}, testsupport.FixtureVersion, nil)
	result := statusCaptureTestWait(t, pending)
	if !errors.Is(result.Err, os.ErrNotExist) || !errors.Is(result.Err, protocol.ErrUnknown) {
		t.Fatalf("Start or empty-capture error was lost: %v", result.Err)
	}
	if result.Started || result.PID != 0 || result.ExitCode != -1 {
		t.Fatalf("failed Start reported process completion: %+v", result)
	}
	statusCaptureTestSnapshot(t, result, queuestatus.QueueSnapshot{}, "")
	statusCaptureTestEvents(t, events, "failed-start", cmd.Args, result)
}

func TestStatusCapturePendingResultSnapshotsAreIndependent(t *testing.T) {
	label := "immutable-label"
	data := queuefixture.StatusPayload(t, map[string]any{
		"7": queuefixture.StatusJob(7, label, queuefixture.Running()),
	}, map[string]any{"default": map[string]any{"status": "Running", "parallel_tasks": 2}})
	want := queuestatus.QueueSnapshot{
		Jobs:   []queuestatus.Job{queuestatus.WithOriginalCommand(queuestatus.Job{ID: 7, Label: &label, State: protocol.StateRunning, Group: "default"}, "runner --root /tmp/task")},
		Groups: map[string]queuestatus.Group{"default": {Status: "Running", ParallelTasks: 2}},
	}
	executable := testsupport.FiniteExecutable(t, "cat \"$1\"\nprintf 'immutable\\n' >&2")
	pending := transport.StartOwnedCaptured(exec.Command(executable, queuefixture.PayloadFile(t, data)), "immutable-status", nil, testsupport.FixtureVersion, nil)
	original := statusCaptureTestWait(t, pending)
	if original.Err != nil {
		t.Fatal(original.Err)
	}
	statusCaptureTestExited(t, original, 0)
	statusCaptureTestSnapshot(t, original, want, "immutable\n")

	// Retain independently obtained views before mutating them. This catches
	// sharing of the snapshot pointer, job slice, label pointer, or group map.
	views := make([]transport.CommandResult, 8)
	completed := make([]bool, len(views))
	var readers sync.WaitGroup
	for index := range views {
		readers.Add(1)
		go func() {
			defer readers.Done()
			views[index], completed[index] = pending.Result()
		}()
	}
	readers.Wait()
	for index, view := range views {
		if !completed[index] {
			t.Fatalf("completed command became pending for reader %d", index)
		}
		statusCaptureTestSnapshot(t, view, want, "immutable\n")
		statusCaptureTestMutateResult(view)
	}
	statusCaptureTestSnapshot(t, original, want, "immutable\n")
	again := transporttest.WaitPending(t, pending)
	statusCaptureTestSnapshot(t, again, want, "immutable\n")
}

func statusCaptureTestWait(t *testing.T, pending *transport.Pending) transport.CommandResult {
	t.Helper()
	// Allow race instrumentation and large fixtures a separate setup bound;
	// this timeout observes the owned process without canceling it.
	result, err := transport.ObserveCommand(t.Context(), pending, hanglimit.Duration)
	if transport.PendingFrom(err) != nil {
		t.Fatalf("finite status fixture did not complete: %v", err)
	}
	return result
}

func statusCaptureTestExited(t *testing.T, result transport.CommandResult, exitCode int) {
	t.Helper()
	if !result.Started || result.PID <= 0 || result.ExitCode != exitCode {
		t.Fatalf("natural process result = %+v, want started process with exit %d", result, exitCode)
	}
}

func statusCaptureTestSnapshot(t *testing.T, result transport.CommandResult, want queuestatus.QueueSnapshot, stderr string) {
	t.Helper()
	snapshot, ok := result.Snapshot()
	if !ok {
		t.Fatal("status capture omitted its parsed snapshot")
	}
	if len(result.Stdout) != 0 || string(result.Stderr) != stderr {
		t.Fatalf("capture retained raw status or lost stderr: stdout bytes=%d stderr=%q", len(result.Stdout), result.Stderr)
	}
	statusCaptureTestSnapshotValue(t, snapshot, want)
}

func statusCaptureTestMutateResult(result transport.CommandResult) {
	snapshot, ok := result.Snapshot()
	if !ok {
		return
	}
	*snapshot.Jobs[0].Label = "mutated label"
	snapshot.Jobs[0].ID = -1
	snapshot.Jobs[0].Group = "mutated group"
	snapshot.Jobs[0] = queuestatus.WithOriginalCommand(snapshot.Jobs[0], "mutated command")
	snapshot.Groups["default"] = queuestatus.Group{Status: "Reset", ParallelTasks: 99}
	snapshot.Groups["added"] = queuestatus.Group{Status: "Paused"}
	snapshot.Jobs = append(snapshot.Jobs, queuestatus.Job{ID: 99})
	result.Stderr[0] = 'X'
}

func statusCaptureTestSnapshotValue(t *testing.T, got, want queuestatus.QueueSnapshot) {
	t.Helper()
	sort.Slice(got.Jobs, func(left, right int) bool { return got.Jobs[left].ID < got.Jobs[right].ID })
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("status snapshot = %+v, want %+v", got, want)
	}
}

func statusCaptureTestEvents(t *testing.T, got []protocol.CommandEvent, commandID string, args []string, result transport.CommandResult) {
	t.Helper()
	want := []protocol.CommandEvent{{CommandID: commandID, Stage: "entry", Argv: args, ExitCode: -1}}
	if result.Started {
		want = append(want, protocol.CommandEvent{CommandID: commandID, Stage: "started", Argv: args, PID: result.PID, ExitCode: -1})
	}
	want = append(want, protocol.CommandEvent{CommandID: commandID, Stage: "completed", Argv: args, PID: result.PID, ExitCode: result.ExitCode})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("capture lifecycle events = %+v, want %+v", got, want)
	}
}
