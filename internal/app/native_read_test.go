package app

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
	workspacefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport"
)

func enableNativeReadRoot(t *testing.T, root string) string {
	t.Helper()
	store, err := taskdir.OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = store.EnableConnectorContext(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	token, err := store.RootTokenContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func runNativeReadForTest(t *testing.T, root, guard string, operation taskread.CatalogOperation, request taskread.CatalogRequest, deps Dependencies) *NativeReadResponse {
	t.Helper()
	request.Version = 1
	data, err := task.MarshalCanonical(request)
	if err != nil {
		t.Fatal(err)
	}
	deps.Input = bytes.NewReader(data)
	var stdout, stderr bytes.Buffer
	code := RunContext(t.Context(), []string{"native-read", string(operation), "--root", root, "--expected-root", guard, "--request", "-", "--json"}, &stdout, &stderr, deps)
	var response Response
	if err = decodePublicReadResponse(stdout.Bytes(), &response); err != nil {
		t.Fatalf("native-read %s exit=%d stdout=%s stderr=%s: %v", operation, code, stdout.Bytes(), stderr.Bytes(), err)
	}
	if code != 0 || response.NativeRead == nil || response.NativeRead.Operation != operation || response.NativeRead.ObservedAt == "" {
		t.Fatalf("native-read %s failed: exit=%d %+v", operation, code, response)
	}
	return response.NativeRead
}

func TestNativeReadSchedulesUsesOwnerHistoryCursorAndKeepsCachedFacts(t *testing.T) {
	root, schedules, definition := scheduleFixture(t)
	first, _, last := seedScheduleHistory(t, schedules, definition)
	guard := enableNativeReadRoot(t, root)
	before, err := schedules.GetOccurrence(t.Context(), first.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	page := runNativeReadForTest(t, root, guard, taskread.ScheduleHistory, taskread.CatalogRequest{ID: definition.ScheduleID, Limit: 2}, Dependencies{})
	if page.ScheduleHistory == nil || len(page.ScheduleHistory.Entries) != 2 || page.ScheduleHistory.Entries[0].Occurrence.TaskID != last.TaskID || page.ScheduleHistory.NextBefore == "" {
		t.Fatalf("history wrapper lost typed page: %+v", page)
	}
	older := runNativeReadForTest(t, root, guard, taskread.ScheduleHistory, taskread.CatalogRequest{ID: definition.ScheduleID, Cursor: page.ScheduleHistory.NextBefore, Limit: 2}, Dependencies{})
	if older.ScheduleHistory == nil || len(older.ScheduleHistory.Entries) != 1 || older.ScheduleHistory.NextBefore != "" {
		t.Fatalf("exclusive history cursor skipped or repeated entries: %+v", older)
	}
	assertScheduleHistoryReleasedOccurrence(t, older.ScheduleHistory.Entries[0].Occurrence, first)
	after, err := schedules.GetOccurrence(t.Context(), first.TaskID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("read wrapper rewrote cached task observations: %+v %v", after, err)
	}
}

func TestNativeReadScheduleInventoryUsesPublicOwners(t *testing.T) {
	root, schedules, definition := scheduleFixture(t)
	_, _, last := seedScheduleHistory(t, schedules, definition)
	guard := enableNativeReadRoot(t, root)
	cases := []struct {
		operation taskread.CatalogOperation
		id        string
		present   func(*NativeReadResponse) bool
	}{
		{taskread.Schedules, "", func(v *NativeReadResponse) bool { return v.Schedules != nil && len(*v.Schedules) == 1 }},
		{taskread.Schedule, definition.ScheduleID, func(v *NativeReadResponse) bool { return v.Schedule != nil && v.Schedule.ID == definition.ScheduleID }},
		{taskread.ScheduleHealth, definition.ScheduleID, func(v *NativeReadResponse) bool { return v.ScheduleHealth != nil }},
		{taskread.SchedulePolicy, definition.ScheduleID, func(v *NativeReadResponse) bool { return v.SchedulePolicy != nil }},
		{taskread.ScheduleExecution, last.TaskID, func(v *NativeReadResponse) bool {
			return v.ScheduleExecution != nil && v.ScheduleExecution.Occurrence.TaskID == last.TaskID && v.ScheduleExecution.Complete
		}},
	}
	for _, test := range cases {
		t.Run(string(test.operation), func(t *testing.T) {
			view := runNativeReadForTest(t, root, guard, test.operation, taskread.CatalogRequest{ID: test.id}, Dependencies{})
			if !test.present(view) {
				t.Fatalf("owner value missing: %+v", view)
			}
		})
	}
}

func TestNativeReadTeamsUsesProductionCatalogAndDefault(t *testing.T) {
	f := newConnectorFixture(t)
	deps, cwd, project := teamsProjectFixture(t)
	exit, registered := runTeamsForTest(t, deps, teamsDefinitionJSON, "register", "--scope", "user", "--definition", "-")
	requireTeamsMutation(t, exit, registered, "register", 1)
	exit, set := runTeamsDefaultForTest(t, deps, cwd, project, "set", "--team-scope", "user", "--team", "review")
	requireTeamsMutation(t, exit, set, "default_set", 0)
	listed := runNativeReadForTest(t, f.store.Root, f.rootToken, taskread.Teams, taskread.CatalogRequest{}, deps)
	if listed.Teams == nil || listed.Teams.Teams == nil || len(*listed.Teams.Teams) != 1 {
		t.Fatalf("team catalog omitted stored row: %+v", listed)
	}
	shown := runNativeReadForTest(t, f.store.Root, f.rootToken, taskread.Team, taskread.CatalogRequest{Scope: "user", TeamID: "review"}, deps)
	if shown.Team == nil || shown.Team.Team == nil || shown.Team.Team.Revision != 1 {
		t.Fatalf("team record missing: %+v", shown)
	}
	selected := runNativeReadForTest(t, f.store.Root, f.rootToken, taskread.TeamDefault, taskread.CatalogRequest{Cwd: cwd, ProjectRoot: project}, deps)
	requireTeamsDefault(t, 0, *selected.TeamDefault, "resolved")
	requireTeamsRevision(t, deps, 1, "Review")
}

func TestNativeReadWorkspaceAndCheckpointInventoryArePassive(t *testing.T) {
	store, resource := workspacefixture.NewResource(t)
	guard := enableNativeReadRoot(t, store.Root)
	before := snapshotRebootTaskFiles(t, store.Root)
	list := runNativeReadForTest(t, store.Root, guard, taskread.Workspaces, taskread.CatalogRequest{}, Dependencies{})
	if list.Workspaces == nil || len(*list.Workspaces) != 1 {
		t.Fatalf("workspace missing from inventory: %+v", list)
	}
	show := runNativeReadForTest(t, store.Root, guard, taskread.Workspace, taskread.CatalogRequest{ID: resource.Request().WorkspaceID}, Dependencies{})
	if show.Workspace == nil || show.Workspace.ID != resource.Request().WorkspaceID || show.Workspace.State != "provisioning" {
		t.Fatalf("passive workspace description changed: %+v", show)
	}
	checkpoints := runNativeReadForTest(t, store.Root, guard, taskread.Checkpoints, taskread.CatalogRequest{}, Dependencies{})
	if checkpoints.Checkpoints == nil || len(*checkpoints.Checkpoints) != 0 {
		t.Fatalf("empty checkpoint inventory lost its type: %+v", checkpoints)
	}
	if after := snapshotRebootTaskFiles(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("inventory reconciled or repaired workspace state")
	}
}

func TestNativeReadRequiresExplicitPhysicalRoot(t *testing.T) {
	for _, args := range [][]string{
		{"task-read", "list", "--expected-root", strings.Repeat("a", 64)},
		{"native-read", "context", "--expected-root", strings.Repeat("a", 64), "--request", "-"},
	} {
		if _, err := ParseArguments(args); err == nil {
			t.Fatalf("implicit root accepted: %v", args)
		}
	}
}

func TestNativeReadSchedulerFailurePreservesOwnerReasonWithoutMutation(t *testing.T) {
	for _, kind := range []string{"absent", "newer"} {
		t.Run(kind, func(t *testing.T) {
			var root, guard, expected string
			if kind == "absent" {
				f := newConnectorFixture(t)
				root, guard, expected = f.store.Root, f.rootToken, "scheduler_not_initialized"
			} else {
				root, _, _ = scheduleFixture(t)
				guard, expected = enableNativeReadRoot(t, root), "scheduler_newer_schema"
				setFutureSchedulerVersion(t, root)
			}
			before := snapshotRebootTaskFiles(t, root)
			failure := runNativeSchedulerFailure(t, root, guard, taskread.Schedules, taskread.CatalogRequest{Limit: 1})
			if failure.ReasonCode != expected || failure.NextAction != "stop_and_report" {
				t.Fatalf("scheduler owner reason was lost: %+v", failure)
			}
			if after := snapshotRebootTaskFiles(t, root); !reflect.DeepEqual(before, after) {
				t.Fatal("scheduler read initialized, migrated or changed existing metadata")
			}
			if kind == "absent" {
				if _, err := os.Lstat(filepath.Join(root, ".scheduler", "schedules.sqlite")); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("read created scheduler database: %v", err)
				}
			}
		})
	}
}

func setFutureSchedulerVersion(t *testing.T, root string) {
	t.Helper()
	// Only this fixture writes a future schema marker; production reads use
	// the scheduler's public compatibility classifier and never mutate SQL.
	database, err := sql.Open("sqlite", filepath.Join(root, ".scheduler", "schedules.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, changeErr := database.ExecContext(t.Context(), "PRAGMA user_version = 999999")
	if err = errors.Join(changeErr, database.Close()); err != nil {
		t.Fatal(err)
	}
}

func runNativeSchedulerFailure(t *testing.T, root, guard string, operation taskread.CatalogOperation, request taskread.CatalogRequest) *DispatchFailureResponse {
	t.Helper()
	var stdout, stderr bytes.Buffer
	request.Version = 1
	data, err := task.MarshalCanonical(request)
	if err != nil {
		t.Fatal(err)
	}
	deps := Dependencies{Input: bytes.NewReader(data)}
	code := RunContext(t.Context(), []string{"native-read", string(operation), "--root", root, "--expected-root", guard, "--request", "-", "--json"}, &stdout, &stderr, deps)
	var response Response
	if err := decodePublicReadResponse(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if code != 1 || response.NativeRead != nil || response.Failure == nil {
		t.Fatalf("scheduler failure fabricated metadata: exit=%d %+v", code, response)
	}
	return response.Failure
}

func TestNativeSchedulerFailureReasonDoesNotHideOperationalFault(t *testing.T) {
	private := errors.New("private-path-or-error-canary")
	for _, test := range []struct {
		name                 string
		cause                error
		reason, code, action string
	}{
		{"absent", fs.ErrNotExist, "scheduler_not_initialized", "observation_failed", "stop_and_report"},
		{"migration", contract.ErrMigrationRequired, "scheduler_migration_required", "observation_failed", "stop_and_report"},
		{"busy", task.ErrLockBusy, "scheduler_busy", "control_busy", "retry_later"},
		{"unknown", private, "scheduler_observation_incomplete", "observation_failed", "stop_and_report"},
		{"mixed absence", errors.Join(fs.ErrNotExist, io.ErrUnexpectedEOF, private), "scheduler_observation_incomplete", "observation_failed", "stop_and_report"},
		{"mixed busy", errors.Join(task.ErrLockBusy, private), "scheduler_observation_incomplete", "observation_failed", "stop_and_report"},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := nativeReadFailure(newResponse("native-read"), schedulerOpenReadFailure(test.cause))
			failure := result.response.Failure
			if failure.ReasonCode != test.reason || failure.Code != test.code || failure.NextAction != test.action || failure.Stage != "scheduler" {
				t.Fatalf("scheduler reason changed owner finding: %+v", failure)
			}
			data, err := json.Marshal(failure)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(data, []byte("canary")) || !errors.Is(result.err, test.cause) {
				t.Fatal("safe projection leaked or discarded original local cause")
			}
		})
	}
}

func TestNativeReadMissingSchedulerRecordIsNotAnUninitializedDatabase(t *testing.T) {
	for _, operation := range []taskread.CatalogOperation{taskread.Schedule, taskread.ScheduleExecution} {
		t.Run(string(operation), func(t *testing.T) {
			root, _, _ := scheduleFixture(t)
			guard := enableNativeReadRoot(t, root)
			before := snapshotRebootTaskFiles(t, root)
			failure := runNativeSchedulerFailure(t, root, guard, operation, taskread.CatalogRequest{ID: strings.Repeat("f", 32)})
			if failure.ReasonCode != "scheduler_record_not_found" || failure.Code != "observation_failed" || failure.NextAction != "stop_and_report" {
				t.Fatalf("missing record misreported store initialization: %+v", failure)
			}
			if after := snapshotRebootTaskFiles(t, root); !reflect.DeepEqual(before, after) {
				t.Fatal("missing scheduler record read changed initialized metadata")
			}
		})
	}
}

func TestNativeSchedulerQueryFailureNeverBorrowsStoreAbsence(t *testing.T) {
	private := errors.New("private-close-canary")
	for _, test := range []struct {
		name         string
		query, close error
		reason       string
	}{
		{"missing record", fs.ErrNotExist, nil, "scheduler_record_not_found"},
		{"wrapped missing record", fmt.Errorf("lookup: %w", fs.ErrNotExist), nil, "scheduler_record_not_found"},
		{"mixed lookup", errors.Join(fs.ErrNotExist, private), nil, "scheduler_observation_incomplete"},
		{"missing plus close fault", fs.ErrNotExist, private, "scheduler_observation_incomplete"},
		{"missing plus absent close", fs.ErrNotExist, fs.ErrNotExist, "scheduler_observation_incomplete"},
		{"close only absent", nil, fs.ErrNotExist, "scheduler_observation_incomplete"},
		{"busy lookup", task.ErrLockBusy, nil, "scheduler_busy"},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := nativeReadFailure(newResponse("native-read"), schedulerQueryReadFailure(test.query, test.close))
			if result.response.Failure.ReasonCode != test.reason {
				t.Fatalf("query failure misreported storage: %+v", result.response.Failure)
			}
			for _, cause := range []error{test.query, test.close} {
				if cause != nil && !errors.Is(result.err, cause) {
					t.Fatal("query/close cause was discarded")
				}
			}
			data, err := json.Marshal(result.response.Failure)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(data, []byte("canary")) {
				t.Fatal("query failure leaked raw close diagnostics")
			}
		})
	}
}
