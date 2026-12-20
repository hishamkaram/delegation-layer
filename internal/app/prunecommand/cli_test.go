package prunecommand_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app"
	prunetest "github.com/hishamkaram/delegation-layer/internal/app/prunecommand/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/prunepolicy"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rootstatus"

	taskprune "github.com/hishamkaram/delegation-layer/internal/app/prune"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"

	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
)

// prunePublicJSON is the public prune document decoded independently of the
// response types, so missing keys stay distinguishable from zero values.
type prunePublicJSON struct {
	SchemaVersion int    `json:"schema_version"`
	Command       string `json:"command"`
	Prune         *struct {
		Action   string         `json:"action"`
		Mode     string         `json:"mode"`
		Cutoff   string         `json:"cutoff"`
		Counts   map[string]int `json:"counts"`
		Refusals map[string]int `json:"refusals"`
		Bytes    map[string]int `json:"bytes"`
		Complete *bool          `json:"complete"`
	} `json:"prune"`
}

// runPruneCLI runs the public context entrypoint and requires its exit code.
func runPruneCLI(t *testing.T, ctx context.Context, args []string, wantCode int) (stdout, stderr []byte) {
	t.Helper()
	var out, errOut bytes.Buffer
	if code := app.RunContext(ctx, args, &out, &errOut, app.Dependencies{}); code != wantCode {
		t.Fatalf("prune %v code=%d want %d stdout=%s stderr=%s", args, code, wantCode, out.String(), errOut.String())
	}
	return out.Bytes(), errOut.Bytes()
}

func decodePruneResponse(t *testing.T, stdout []byte) controlresponse.Envelope {
	t.Helper()
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout, &response); err != nil {
		t.Fatal(err)
	}
	if response.TaskPrune == nil {
		t.Fatalf("response has no prune report: %s", stdout)
	}
	return response
}

func requireJSONKeys(t *testing.T, object string, values map[string]int, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if _, ok := values[key]; !ok {
			t.Errorf("%s lacks %s", object, key)
		}
	}
}

func TestTasksPruneUnreadableSealIsAFault(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read a mode-zero file")
	}
	f := prunetest.New(t)
	td, _ := lifecyclefixture.NewAppTaskInStoreWithSupervisorConfig(t, f.Store, strings.Repeat("a", 32), true, nil, supervisorroot.ConfigPath(f.Root))
	custodyfixture.RecordLifetime(t, td, custodyfixture.NewPlacement(t), lifetimerecord.LifetimeTerminationCompleted)
	path := filepath.Join(td.Dir, "provider.exit")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	args := []string{"tasks", "prune", "--root", f.Root, "--older-than", "1h", "--json"}
	wantFact := controlresponse.ControlFact{ResourceKind: "task", ResourceID: td.TaskID, FactKind: "task_retirement", Name: "tasks/" + td.TaskID, ReasonCode: "evidence_fault", NextAction: "stop_and_report"}
	wantFaults := []taskprune.Fault{{TaskID: td.TaskID, ReasonCode: "evidence_fault"}}
	for _, mode := range []string{"preview", "apply"} {
		t.Run(mode, func(t *testing.T) {
			cmd := args
			if mode == "apply" {
				cmd = append(cmd, "--apply")
			}
			stdout, _ := runPruneCLI(t, t.Context(), cmd, 1)
			response := decodePruneResponse(t, stdout)
			report, fact := response.TaskPrune, response.ControlFact
			if report.Counts != (taskprune.Counts{Examined: 1, Faulted: 1}) || len(report.Refusals) != 0 ||
				!slices.Equal(report.Faults, wantFaults) || fact == nil || *fact != wantFact || report.NextAction != "stop_and_report" {
				t.Fatalf("unreadable seal: %s", stdout)
			}
			f.RequireRetired(t, td.TaskID, false)
		})
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, _ := runPruneCLI(t, t.Context(), append(args, "--apply"), 0)
	report := decodePruneResponse(t, stdout).TaskPrune
	if report.Counts != (taskprune.Counts{Examined: 1, Refused: 1}) || report.Refusals["collect_required"] != 1 {
		t.Fatalf("readable unpublished seal: %s", stdout)
	}
	f.RequireRetired(t, td.TaskID, false)
}

func TestTasksPruneJSONShape(t *testing.T) {
	f := prunetest.New(t)
	f.Task(t, true)
	stdout, _ := runPruneCLI(t, t.Context(), []string{"tasks", "prune", "--root", f.Root, "--older-than", "1h", "--json"}, 0)
	var decoded prunePublicJSON
	if err := json.Unmarshal(stdout, &decoded); err != nil {
		t.Fatal(err)
	}
	prune := decoded.Prune
	if decoded.SchemaVersion != commandoutput.SchemaVersion || decoded.Command != "tasks" || prune == nil {
		t.Fatalf("JSON envelope = %s", stdout)
	}
	if prune.Action != "prune" || prune.Mode != "preview" || prune.Complete == nil || !*prune.Complete {
		t.Fatalf("JSON prune = %s", stdout)
	}
	if _, err := time.Parse(time.RFC3339Nano, prune.Cutoff); err != nil {
		t.Fatalf("cutoff %q: %v", prune.Cutoff, err)
	}
	requireJSONKeys(t, "counts", prune.Counts, "examined", "eligible", "retired", "reclaimed", "cleanup_pending", "refused")
	requireJSONKeys(t, "bytes", prune.Bytes, "logical_candidates", "logical_retired")
	// The task closed just now, and no private supervisor binding exists.
	if prune.Counts["examined"] != 1 || prune.Refusals["too_recent"]+prune.Refusals["queue_unobserved"] != 1 {
		t.Fatalf("JSON counts = %s", stdout)
	}
}

// TestTasksPruneCancelledInvocationIsCleanlyInterrupted drives the public
// context entrypoint that the CLI binds to SIGINT, SIGTERM and SIGHUP.
func TestTasksPruneCancelledInvocationIsCleanlyInterrupted(t *testing.T) {
	f := prunetest.New(t)
	f.Task(t, true)
	before := rootstatus.Snapshot(t, f.Root)
	args := []string{"tasks", "prune", "--root", f.Root, "--older-than", "1h", "--apply", "--json"}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	stdout, stderr := runPruneCLI(t, cancelled, args, 3)
	requireCleanPruneInterruption(t, decodePruneResponse(t, stdout), stderr)
	if !reflect.DeepEqual(before, rootstatus.Snapshot(t, f.Root)) {
		t.Fatal("a prune cancelled before its first task changed the state root")
	}
	stdout, _ = runPruneCLI(t, t.Context(), args, 0)
	rerun := decodePruneResponse(t, stdout).TaskPrune
	if !rerun.Complete || rerun.Interrupted || rerun.Counts.Examined != 1 {
		t.Fatalf("rerun response = %s", stdout)
	}
}

// requireCleanPruneInterruption requires partial progress with no fault,
// error, control fact or diagnostic.
func requireCleanPruneInterruption(t *testing.T, response controlresponse.Envelope, stderr []byte) {
	t.Helper()
	report := response.TaskPrune
	if !report.Interrupted || report.Complete || report.NextAction != prunepolicy.NextRerun {
		t.Fatalf("cancelled prune report = %+v", report)
	}
	if response.Error != "" || response.ControlFact != nil || report.Counts.Faulted != 0 || len(stderr) != 0 {
		t.Fatalf("cancelled prune reported a fault: error=%q fact=%+v faulted=%d stderr=%s", response.Error, response.ControlFact, report.Counts.Faulted, stderr)
	}
}
