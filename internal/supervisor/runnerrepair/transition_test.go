package runnerrepair

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair/internal/receipts"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair/internal/repairfixture"
	fixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	fixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// queueRepairInvocations returns the supervisor subcommands the fixture
// client was asked to run, in order.
func queueRepairInvocations(t *testing.T, logPath string) []string {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var subcommands []string
	for _, invocation := range strings.Split(string(data), "---\n") {
		arguments := strings.Split(strings.TrimSpace(invocation), "\n")
		if len(arguments) >= 3 {
			subcommands = append(subcommands, strings.TrimPrefix(arguments[2], "arg="))
		}
	}
	return subcommands
}

func onlyObservations(subcommands []string) bool {
	for _, subcommand := range subcommands {
		if subcommand != "status" && subcommand != "--version" {
			return false
		}
	}
	return true
}

// The queue repair rewrites a queued command on the strength of earlier
// repair receipts. Through the whole repair, with one eligible queued
// inspection row read from the supervisor and a receipt that is visible but
// cannot be proven durable, the repair reports uncertain durability and
// issues nothing but observations. Once the proof succeeds the same repair
// hands its replacement to the supervisor client. That client refuses it
// here, because only a private supervisor's rows may be edited and this
// fixture's supervisor is external; the refusal shows the plan was handed
// over, which the unproven attempt never did.
func TestQueueRepairHandsOverNoReplacementOverAnUnprovenReceipt(t *testing.T) {
	fixture := newQueuedInspectionUpgradeFixture(t)
	client, logPath, statusPath := newQueueRepairClient(t, fixture.supervisor)
	queued := fixture.replacement
	writeQueuedRow(t, statusPath, queued.NumericID, queued.Label, queued.OldRunner, queued.InspectionGroup)
	receipt := receipts.Record{
		SchemaVersion: task.SchemaVersion, Revision: receipts.Revision,
		Supervisor:         fixturegeneration.GenerationBinding(fixture.store.Root, "earlier repair generation"),
		RunnerExecutable:   filepath.Join(t.TempDir(), "earlier-installation", "delegate-run"),
		ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1,
	}
	data, err := controlrecord.MarshalCanonical(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if err = receipts.Publish(t.Context(), fixture.store, "r-"+taskdigest.ComputeSHA256(data)[:48]+".json", receipt); err != nil {
		t.Fatal(err)
	}
	if err = os.Truncate(logPath, 0); err != nil {
		t.Fatal(err)
	}

	fixture.store.SetFaultInjector(&repairfixture.ReceiptBarrier{Directory: filepath.Join(fixture.store.Root, "runner-repair")})
	err = repairQueuedRunnerCommandsToTarget(t.Context(), fixture.store, client, queued.NewRunner)
	fixture.store.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("queue repair over an unproven receipt = %v, want uncertain durability", err)
	}
	if issued := queueRepairInvocations(t, logPath); !onlyObservations(issued) {
		t.Fatalf("queue repair over an unproven receipt issued %v, want observations only", issued)
	}

	retryErr := repairQueuedRunnerCommandsToTarget(t.Context(), fixture.store, client, queued.NewRunner)
	if !errors.Is(retryErr, queueprotocol.ErrBinding) || errors.Is(retryErr, prooferr.ErrUncertainDurability) {
		t.Fatalf("queue repair with a proven receipt = %v, want the replacement handed to the client, which refuses an external supervisor", retryErr)
	}
}

// The queue repair rewrites a queued task row on the task records it read to
// plan the replacement. Through the whole repair, with those records visible
// but unproven, the repair reports uncertain durability and issues nothing but
// observations; once the proof succeeds it hands the replacement over, which
// this fixture's external supervisor refuses.
func TestQueueRepairHandsOverNoTaskReplacementOverUnprovenTaskRecords(t *testing.T) {
	fixture := newQueuedInspectionUpgradeFixture(t)
	client, logPath, statusPath := newQueueRepairClient(t, fixture.supervisor)
	runner := filepath.Join(fixturepaths.CanonicalTempDir(t), "delegate-run")
	fixtureexecutable.WriteExecutable(t, runner, "managed task runner")
	td, req, meta := repairfixture.NewTaskFor(t, fixture.store, runner, taskmeta.RunnerOwnershipManaged, client.Binding())
	defer repairfixture.CloseTask(t, fixture.store, td)
	controlfixture.CommitRoutedTaskSubmission(t, td, meta.SupervisorConfig)
	writeQueuedRow(t, statusPath, 23, "delegate:"+fixture.store.RootID+":"+req.TaskID, runner, "default")
	if err := os.Truncate(logPath, 0); err != nil {
		t.Fatal(err)
	}

	fixture.store.SetFaultInjector(&repairfixture.TaskBarrier{Directory: td.Dir})
	err := repairQueuedRunnerCommandsToTarget(t.Context(), fixture.store, client, fixture.replacement.NewRunner)
	fixture.store.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("queue repair over unproven task records = %v, want uncertain durability", err)
	}
	if issued := queueRepairInvocations(t, logPath); !onlyObservations(issued) {
		t.Fatalf("queue repair over unproven task records issued %v, want observations only", issued)
	}

	retryErr := repairQueuedRunnerCommandsToTarget(t.Context(), fixture.store, client, fixture.replacement.NewRunner)
	if !errors.Is(retryErr, queueprotocol.ErrBinding) || errors.Is(retryErr, prooferr.ErrUncertainDurability) {
		t.Fatalf("queue repair with proven task records = %v, want the replacement handed to the client, which refuses an external supervisor", retryErr)
	}
}

// newQueueRepairClient returns a client of the fixture supervisor that can read
// its queue. The fixture's own client observes with a window shorter than the
// supervisor's status delay.
func newQueueRepairClient(t *testing.T, supervisor *pueue.Client) (client *pueue.Client, logPath, statusPath string) {
	t.Helper()
	base := filepath.Dir(supervisor.Binding().ConfigPath)
	logPath, statusPath = filepath.Join(base, "invocations.log"), filepath.Join(base, "status.json")
	client, err := pueue.NewClient(supervisor.Binding(), pueue.Options{
		Environment:        append(os.Environ(), "FAKE_LOG="+logPath, "FAKE_STATUS="+statusPath),
		ObservationTimeout: pueue.DefaultObservationTimeout,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return client, logPath, statusPath
}

// writeQueuedRow publishes one queued supervisor row in the fixture status.
func writeQueuedRow(t *testing.T, statusPath string, id int64, label, runner, group string) {
	t.Helper()
	const queuedAt = "2026-09-13T20:00:00.123456789Z"
	status, err := json.Marshal(map[string]any{
		"tasks": map[string]any{strconv.FormatInt(id, 10): map[string]any{
			"id": id, "created_at": queuedAt,
			"original_command": runner, "command": runner,
			"path": "/tmp", "envs": map[string]string{}, "group": group,
			"dependencies": []int64{}, "priority": int32(0), "label": label,
			"status": map[string]any{"Queued": map[string]any{"enqueued_at": queuedAt}},
		}},
		"groups": map[string]any{group: map[string]any{"status": "Running", "parallel_tasks": 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(statusPath, status, 0o600); err != nil {
		t.Fatal(err)
	}
}
