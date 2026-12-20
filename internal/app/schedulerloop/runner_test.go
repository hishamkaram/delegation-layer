package schedulerloop_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/startupfixture"

	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"

	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type schedulerRunnerRequest struct {
	name   string
	global bool
	json   bool
}

func schedulerRunnerRequests() []schedulerRunnerRequest {
	return []schedulerRunnerRequest{
		{name: "global/human", global: true},
		{name: "global/json", global: true, json: true},
		{name: "postcommand/human"},
		{name: "postcommand/json", json: true},
	}
}

func (r schedulerRunnerRequest) arguments(root, runner string) []string {
	args := []string{"--root", root}
	if r.global {
		args = append(args, "--runner", runner, "scheduler", "run")
	} else {
		args = append(args, "scheduler", "run", "--runner", runner)
	}
	if r.json {
		args = append(args, "--json")
	}
	return args
}

func TestSchedulerCustomRunnerRejectsBeforeRootInitialization(t *testing.T) {
	for _, request := range schedulerRunnerRequests() {
		t.Run(request.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "absent")
			runner := filepath.Join(t.TempDir(), "custom-delegate-run")
			execfixture.WriteExecutable(t, runner, "custom runner")
			var stdout, stderr bytes.Buffer
			code := app.RunContext(startupfixture.Context(t), request.arguments(root, runner), &stdout, &stderr, schedulerRunnerRejectionDependencies(t))
			requireSchedulerRunnerRejection(t, request.json, code, &stdout, &stderr)
			if _, err := os.Lstat(root); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("custom runner rejection created the missing root or inspection failed: %v", err)
			}
		})
	}
}

func TestSchedulerCustomRunnerRejectsBeforeExistingOwnerLease(t *testing.T) {
	for _, request := range schedulerRunnerRequests() {
		t.Run(request.name, func(t *testing.T) {
			root, store, definition := schedulefixture.New(t)
			first, skipEnd, active := schedulefixture.SeedHistory(t, store, definition)
			holdSchedulerRunnerOwnerLease(t, root)
			runner := filepath.Join(t.TempDir(), "custom-delegate-run")
			execfixture.WriteExecutable(t, runner, "custom runner")
			var stdout, stderr bytes.Buffer
			code := app.RunContext(startupfixture.Context(t), request.arguments(root, runner), &stdout, &stderr, schedulerRunnerRejectionDependencies(t))
			requireSchedulerRunnerRejection(t, request.json, code, &stdout, &stderr)
			requireSchedulerRunnerStoreUnchanged(t, store, definition, first, skipEnd, active)
		})
	}
}

func requireSchedulerRunnerRejection(t *testing.T, jsonOutput bool, code int, stdout, stderr *bytes.Buffer) {
	t.Helper()
	if code != 2 {
		t.Errorf("scheduler custom runner exit=%d, want 2; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	message := stderr.String()
	if jsonOutput {
		var response controlresponse.Envelope
		if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
			t.Fatalf("decode scheduler response %q: %v; stderr=%q", stdout.String(), err, stderr.String())
		}
		if response.SchemaVersion != commandoutput.SchemaVersion || response.Command != "scheduler" || stderr.Len() != 0 {
			t.Errorf("scheduler response=%+v stderr=%q", response, stderr.String())
		}
		message = response.Error
	}
	startupfixture.RequireGuidance(t, message)
}

// The store owns cursor/history/reservations; rejected startup has no mutation
// authority. Read through its domain API, independent of SQLite file layout.
func requireSchedulerRunnerStoreUnchanged(t *testing.T, store contract.Store, definition contract.Definition, first scheduleoccurrence.Occurrence, skipEnd time.Time, active scheduleoccurrence.Occurrence) {
	t.Helper()
	stored, err := store.GetSchedule(t.Context(), definition.ScheduleID)
	if err != nil || stored.State != contract.StateEnabled || !stored.Cursor.Equal(active.Due) {
		t.Errorf("custom runner rejection changed the schedule cursor/state: %+v err=%v", stored, err)
	}
	wantHistory := contract.HistoryPageResult{Entries: []contract.HistoryEntry{
		contract.OccurrenceEntry(active),
		contract.SkipEntry(contract.SkipSpan{From: first.Due, To: skipEnd, Reason: contract.SkipMissedUnavailable}),
		contract.OccurrenceEntry(first),
	}}
	history, err := store.History(t.Context(), contract.HistoryPage{ScheduleID: definition.ScheduleID, Limit: contract.MaxPageLimit})
	if err != nil || !reflect.DeepEqual(history, wantHistory) {
		t.Errorf("custom runner rejection changed history: got=%+v want=%+v err=%v", history, wantHistory, err)
	}
	wantActive := contract.ActivePageResult{Occurrences: []scheduleoccurrence.Occurrence{active}}
	reservations, err := store.ActiveOccurrences(t.Context(), contract.ActivePage{Limit: contract.MaxPageLimit})
	if err != nil || !reflect.DeepEqual(reservations, wantActive) {
		t.Errorf("custom runner rejection changed reservations: got=%+v want=%+v err=%v", reservations, wantActive, err)
	}
	for _, want := range []scheduleoccurrence.Occurrence{first, active} {
		occurrence, readErr := store.GetOccurrence(t.Context(), want.TaskID)
		if readErr != nil || !reflect.DeepEqual(occurrence, want) {
			t.Errorf("custom runner rejection changed occurrence %s: got=%+v want=%+v err=%v", want.TaskID, occurrence, want, readErr)
		}
	}
}

func holdSchedulerRunnerOwnerLease(t *testing.T, root string) {
	t.Helper()
	state, err := taskdir.OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := state.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	lease, err := scheduler.AcquireOwnerLease(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
}

func TestSchedulerAutomaticInjectedRunnerReachesOwnerLease(t *testing.T) {
	root, _, _ := schedulefixture.New(t)
	holdSchedulerRunnerOwnerLease(t, root)
	deps := schedulerStartupDependencies(t)
	deps.RunnerExecutable = filepath.Join(t.TempDir(), "delegate-run")
	execfixture.WriteExecutable(t, deps.RunnerExecutable, "automatic runner")
	var stdout, stderr bytes.Buffer
	code := app.RunContext(startupfixture.Context(t), []string{"scheduler", "run", "--root", root, "--json"}, &stdout, &stderr, deps)
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("decode scheduler response %q: %v; stderr=%q", stdout.String(), err, stderr.String())
	}
	if code != 1 || !strings.Contains(response.Error, task.ErrLockBusy.Error()) {
		t.Fatalf("automatic runner did not reach owner lease: code=%d response=%+v stderr=%q", code, response, stderr.String())
	}
}

func schedulerRunnerRejectionDependencies(t *testing.T) app.Dependencies {
	t.Helper()
	deps := schedulerStartupDependencies(t)
	deps.PredicateRegistry = startupfixture.RejectStore(t, nativecatalog.Predicates)
	return deps
}
