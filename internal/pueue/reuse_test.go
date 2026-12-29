package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/commandlog"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/transporttest"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"golang.org/x/sys/unix"
)

func TestPrivateMaintenanceSerializesSubmissionAndRejectsReusedID(t *testing.T) {
	fixture := newNumericIDRemovalTestFixture(t)
	removal, release := holdNumericIDRemovalTestCommand(t, fixture.supervisor.client)

	// Removal has already observed the old terminal row and started remove.
	// A valid Submit must wait before it can consume its permit or issue add.
	faultContext, cancelFault := context.WithTimeout(t.Context(), 50*time.Millisecond)
	blocked, submitErr := fixture.supervisor.client.SubmitStagedWithGate(faultContext, fixture.permit, fixture.launch, recordedStagedCapabilityGate(), func(queueobservation.Observation) error {
		t.Error("a submission excluded by numeric-ID removal reached its commit")
		return nil
	})
	cancelFault()
	for _, pending := range transport.PendingHandles(submitErr) {
		transporttest.WaitPending(t, pending)
	}
	if !errors.Is(submitErr, context.DeadlineExceeded) || blocked.Matched || fixture.permit.IsConsumed() {
		t.Fatalf("submission interleaved with numeric-ID removal: observation=%+v consumed=%t err=%v", blocked, fixture.permit.IsConsumed(), submitErr)
	}
	requireNoStagedSubmissionMarker(t, fixture.taskDir, "after queue contention")
	release()
	removal.requireCompleted(t)
	gatePath := filepath.Join(filepath.Dir(fixture.supervisor.configPath), "numeric-remove-release")
	if removeErr := os.Remove(gatePath); removeErr != nil {
		t.Fatal(removeErr)
	}
	assertNumericIDRemovalTestReuse(t, fixture)
}

func assertNumericIDRemovalTestReuse(t *testing.T, fixture numericIDRemovalTestFixture) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	// Retrying the same unconsumed permit must now work. The fixture reuses ID
	// zero only after remove emptied its queue, just as Pueue's allocator does.
	added := submitNumericIDRemovalTestReuse(t, ctx, fixture)
	run := newPrivateQueueMaintenanceRun(fixture.supervisor.client, false)
	staleErr := run.withBegunGeneration(ctx, func(lockedContext context.Context) error {
		_, removeErr := run.worker.removeCapturedPrivateCleanup(lockedContext, &fixture.capture)
		return removeErr
	})
	if !errors.Is(staleErr, ErrCleanupAuthorization) {
		t.Fatalf("stale capture was allowed to remove a different terminal task at reused ID zero: %v", staleErr)
	}
	retained, reconcileErr := fixture.supervisor.client.Reconcile(ctx, added.Identity)
	if reconcileErr != nil || !retained.Matched || retained.NumericTaskID != 0 || retained.State != protocol.StateEnded {
		t.Fatalf("stale removal changed the replacement row: observation=%+v err=%v", retained, reconcileErr)
	}
	commands := commandlog.Read(t, fixture.supervisor.logPath)
	if commandlog.Count(commands, "remove") != 1 || commandlog.Count(commands, "add") != 1 || commandlog.Count(commands, "enqueue") != 1 {
		t.Fatalf("unexpected numeric-ID mutations: %v", commands)
	}
}

func submitNumericIDRemovalTestReuse(t *testing.T, ctx context.Context, fixture numericIDRemovalTestFixture) queueobservation.Observation {
	t.Helper()
	var committed []queueobservation.Observation
	added, addErr := fixture.supervisor.client.SubmitStagedWithGate(ctx, fixture.permit, fixture.launch, recordedStagedCapabilityGate(), func(candidate queueobservation.Observation) error {
		committed = append(committed, candidate)
		if commandlog.Count(commandlog.Read(t, fixture.supervisor.logPath), "enqueue") != 0 {
			t.Error("the reused numeric ID was enqueued before its receipt was committed")
		}
		return nil
	})
	for _, pending := range transport.PendingHandles(addErr) {
		transporttest.WaitPending(t, pending)
	}
	if addErr != nil || !added.Matched || added.NumericTaskID != 0 || added.State != protocol.StateStashed || len(committed) != 1 || committed[0] != added {
		t.Fatalf("submission did not reuse the empty queue's ID after removal: observation=%+v committed=%+v err=%v", added, committed, addErr)
	}
	return added
}

type numericIDRemovalTestFixture struct {
	supervisor *fakeSupervisor
	permit     *taskdir.SubmissionReservation
	taskDir    *taskdir.TaskDir
	launch     protocol.Launch
	capture    privateCleanupCapture
}

func newNumericIDRemovalTestFixture(t *testing.T) numericIDRemovalTestFixture {
	t.Helper()
	private := supervisorfixture.New(t)
	supervisorfixture.WriteExecutable(t, private.ClientPath, numericIDRemovalTestScript+supervisorfixture.Client)
	ctx, cancel := context.WithTimeout(t.Context(), privateFixtureSetupTimeout)
	defer cancel()
	client, err := BindPrivate(ctx, private.ClientPath, private.DaemonPath, private.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateFixtureSetupTimeout, SuccessfulCleanupAuthorizer: allowSuccessfulCleanupForTest})
	supervisorLeaseTestSettleClient(t, client, err)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Dir(client.Binding().ConfigPath)
	fake := &fakeSupervisor{
		client: client, executable: private.ClientPath, configPath: client.Binding().ConfigPath,
		statusPath: filepath.Join(base, "test-status.json"), logPath: filepath.Join(base, "numeric-mutations.log"),
	}
	newTask := newTaskFixture(t, client.Binding())
	permit, err := newTask.taskDir.ReserveSubmissionContext(t.Context(), client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := permit.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	record, err := permit.Record()
	if err != nil {
		t.Fatal(err)
	}
	oldTaskID := "0" + record.TaskID[1:]
	if record.TaskID[0] == '0' {
		oldTaskID = "1" + record.TaskID[1:]
	}
	id := int64(0)
	oldIdentity := protocol.Identity{
		RootID: record.RootID, TaskID: oldTaskID, NumericTaskID: &id,
		SpecSHA256: strings.Repeat("c", 64), MetaSHA256: strings.Repeat("d", 64),
	}
	queuefixture.WriteStatus(t, fake.statusPath, oldIdentity.RootID, oldIdentity.TaskID, id, protocol.StateEnded)
	empty := queuefixture.StatusPayload(t, map[string]any{}, map[string]any{})
	if writeErr := os.WriteFile(filepath.Join(base, "numeric-empty.json"), empty, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	replacement := *fake
	replacement.statusPath = filepath.Join(base, "numeric-replacement.json")
	queuefixture.WriteStatus(t, replacement.statusPath, record.RootID, record.TaskID, id, protocol.StateEnded)
	var capture privateCleanupCapture
	run := newPrivateQueueMaintenanceRun(client, false)
	if err = run.withBegunGeneration(ctx, func(lockedContext context.Context) error {
		var captureErr error
		capture, captureErr = run.worker.capturePrivateCleanup(lockedContext, false)
		return captureErr
	}); err != nil {
		t.Fatal(err)
	}
	return numericIDRemovalTestFixture{
		supervisor: fake, permit: permit, taskDir: newTask.taskDir, capture: capture,
		launch: protocol.Launch{RunnerExecutable: private.ClientPath, RootPath: newTask.store.Root},
	}
}

func holdNumericIDRemovalTestCommand(t *testing.T, client *Client) (*privateMaintenancePassRun, func()) {
	t.Helper()
	gatePath := filepath.Join(filepath.Dir(client.Binding().ConfigPath), "numeric-remove-release")
	if err := unix.Mkfifo(gatePath, 0o600); err != nil {
		t.Fatal(err)
	}
	gate, err := os.OpenFile(gatePath, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := gate.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	remover, err := client.WithObservationTimeout(10 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	signalStarted := sync.OnceFunc(func() { close(started) })
	remover.options.Observer = func(event protocol.CommandEvent) {
		if event.Stage == "started" && len(event.Argv) > 3 && event.Argv[3] == "remove" {
			signalStarted()
		}
	}
	release := sync.OnceFunc(func() {
		if _, writeErr := gate.WriteString("release\n"); writeErr != nil {
			t.Error(writeErr)
		}
	})
	pass := startPrivateMaintenancePass(t, remover, release)
	pass.awaitBeforeCompletion(t, started, "cleanup removal command")
	return pass, release
}

const numericIDRemovalTestScript = `#!/bin/sh
set -eu
case "${3-}" in
  --version) printf '%s\n' 'pueue 4.0.4'; exit 0 ;;
  remove|add|enqueue)
    base=${2%/*}
    {
      printf 'argc=%s\n' "$#"
      for arg in "$@"; do printf 'arg=%s\n' "$arg"; done
      printf '%s\n' '---'
    } >> "$base/numeric-mutations.log"
    if [ "$3" = remove ]; then
      [ "${4-}" = 0 ] || exit 64
      if [ -p "$base/numeric-remove-release" ]; then
        IFS= read -r release < "$base/numeric-remove-release"
      fi
      cp "$base/numeric-empty.json" "$base/test-status.json"
      exit 0
    fi
    if [ "$3" = enqueue ]; then
      [ "${4-}" = 0 ] || exit 64
      cp "$base/numeric-replacement.json" "$base/test-status.json"
      exit 0
    fi
    cmp -s "$base/numeric-empty.json" "$base/test-status.json" || exit 65
    printf '%s\n' 0
    exit 0
    ;;
esac
`
