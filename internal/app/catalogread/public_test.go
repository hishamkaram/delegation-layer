package catalogread_test

import (
	"bytes"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/readresponse"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskfiles"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"

	teamcli "github.com/hishamkaram/delegation-layer/internal/app/teamcommand/testsupport/cli"

	"github.com/hishamkaram/delegation-layer/internal/app/nativeread"
	teamfixture "github.com/hishamkaram/delegation-layer/internal/app/teamcommand/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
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

func runNativeReadForTest(t *testing.T, root, guard string, operation taskread.CatalogOperation, request taskread.CatalogRequest, deps app.Dependencies) *nativeread.Response {
	t.Helper()
	request.Version = 1
	data, err := controlrecord.MarshalCanonical(request)
	if err != nil {
		t.Fatal(err)
	}
	deps.Input = bytes.NewReader(data)
	var stdout, stderr bytes.Buffer
	code := app.RunContext(t.Context(), []string{"native-read", string(operation), "--root", root, "--expected-root", guard, "--request", "-", "--json"}, &stdout, &stderr, deps)
	var response controlresponse.Envelope
	if err = readresponse.Decode(stdout.Bytes(), &response); err != nil {
		t.Fatalf("native-read %s exit=%d stdout=%s stderr=%s: %v", operation, code, stdout.Bytes(), stderr.Bytes(), err)
	}
	if code != 0 || response.NativeRead == nil || response.NativeRead.Operation != operation || response.NativeRead.ObservedAt == "" {
		t.Fatalf("native-read %s failed: exit=%d %+v", operation, code, response)
	}
	return response.NativeRead
}

func TestNativeReadSchedulesUsesOwnerHistoryCursorAndKeepsCachedFacts(t *testing.T) {
	root, schedules, definition := schedulefixture.New(t)
	first, _, last := schedulefixture.SeedHistory(t, schedules, definition)
	guard := enableNativeReadRoot(t, root)
	before, err := schedules.GetOccurrence(t.Context(), first.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	page := runNativeReadForTest(t, root, guard, taskread.ScheduleHistory, taskread.CatalogRequest{ID: definition.ScheduleID, Limit: 2}, app.Dependencies{})
	if page.ScheduleHistory == nil || len(page.ScheduleHistory.Entries) != 2 || page.ScheduleHistory.Entries[0].Occurrence.TaskID != last.TaskID || page.ScheduleHistory.NextBefore == "" {
		t.Fatalf("history wrapper lost typed page: %+v", page)
	}
	older := runNativeReadForTest(t, root, guard, taskread.ScheduleHistory, taskread.CatalogRequest{ID: definition.ScheduleID, Cursor: page.ScheduleHistory.NextBefore, Limit: 2}, app.Dependencies{})
	if older.ScheduleHistory == nil || len(older.ScheduleHistory.Entries) != 1 || older.ScheduleHistory.NextBefore != "" {
		t.Fatalf("exclusive history cursor skipped or repeated entries: %+v", older)
	}
	schedulefixture.AssertReleased(t, older.ScheduleHistory.Entries[0].Occurrence, first)
	after, err := schedules.GetOccurrence(t.Context(), first.TaskID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("read wrapper rewrote cached task observations: %+v %v", after, err)
	}
}

func TestNativeReadScheduleInventoryUsesPublicOwners(t *testing.T) {
	root, schedules, definition := schedulefixture.New(t)
	_, _, last := schedulefixture.SeedHistory(t, schedules, definition)
	guard := enableNativeReadRoot(t, root)
	cases := []struct {
		operation taskread.CatalogOperation
		id        string
		present   func(*nativeread.Response) bool
	}{
		{taskread.Schedules, "", func(v *nativeread.Response) bool { return v.Schedules != nil && len(*v.Schedules) == 1 }},
		{taskread.Schedule, definition.ScheduleID, func(v *nativeread.Response) bool { return v.Schedule != nil && v.Schedule.ID == definition.ScheduleID }},
		{taskread.ScheduleHealth, definition.ScheduleID, func(v *nativeread.Response) bool { return v.ScheduleHealth != nil }},
		{taskread.SchedulePolicy, definition.ScheduleID, func(v *nativeread.Response) bool { return v.SchedulePolicy != nil }},
		{taskread.ScheduleExecution, last.TaskID, func(v *nativeread.Response) bool {
			return v.ScheduleExecution != nil && v.ScheduleExecution.Occurrence.TaskID == last.TaskID && v.ScheduleExecution.Complete
		}},
	}
	for _, test := range cases {
		t.Run(string(test.operation), func(t *testing.T) {
			view := runNativeReadForTest(t, root, guard, test.operation, taskread.CatalogRequest{ID: test.id}, app.Dependencies{})
			if !test.present(view) {
				t.Fatalf("owner value missing: %+v", view)
			}
		})
	}
}

func TestNativeReadTeamsUsesProductionCatalogAndDefault(t *testing.T) {
	f := connectorfixture.Open(t)
	source, cwd, project := teamcli.Project(t)
	deps := app.Dependencies{Environment: source.Environment, TeamCatalogPath: source.Path}
	invoke := func(args []string, input io.Reader, stdout, stderr io.Writer) int {
		cli := deps
		cli.Input = input
		return app.Run(args, stdout, stderr, cli)
	}
	exit, registered := teamcli.Run(t, invoke, teamfixture.Definition, "register", "--scope", "user", "--definition", "-")
	teamcli.RequireMutation(t, exit, registered, "register", 1)
	exit, set := teamcli.Default(t, invoke, cwd, project, "set", "--team-scope", "user", "--team", "review")
	teamcli.RequireMutation(t, exit, set, "default_set", 0)
	listed := runNativeReadForTest(t, f.Store.Root, f.RootToken, taskread.Teams, taskread.CatalogRequest{}, deps)
	if listed.Teams == nil || listed.Teams.Teams == nil || len(*listed.Teams.Teams) != 1 {
		t.Fatalf("team catalog omitted stored row: %+v", listed)
	}
	shown := runNativeReadForTest(t, f.Store.Root, f.RootToken, taskread.Team, taskread.CatalogRequest{Scope: "user", TeamID: "review"}, deps)
	if shown.Team == nil || shown.Team.Team == nil || shown.Team.Team.Revision != 1 {
		t.Fatalf("team record missing: %+v", shown)
	}
	selected := runNativeReadForTest(t, f.Store.Root, f.RootToken, taskread.TeamDefault, taskread.CatalogRequest{Cwd: cwd, ProjectRoot: project}, deps)
	teamcli.RequireDefault(t, 0, *selected.TeamDefault, "resolved")
	teamcli.RequireRevision(t, invoke, 1, "Review")
}

func TestNativeReadWorkspaceAndCheckpointInventoryArePassive(t *testing.T) {
	store, resource := resourcefixture.NewResource(t)
	guard := enableNativeReadRoot(t, store.Root)
	before := taskfiles.Snapshot(t, store.Root)
	list := runNativeReadForTest(t, store.Root, guard, taskread.Workspaces, taskread.CatalogRequest{}, app.Dependencies{})
	if list.Workspaces == nil || len(*list.Workspaces) != 1 {
		t.Fatalf("workspace missing from inventory: %+v", list)
	}
	show := runNativeReadForTest(t, store.Root, guard, taskread.Workspace, taskread.CatalogRequest{ID: resource.Request().WorkspaceID}, app.Dependencies{})
	if show.Workspace == nil || show.Workspace.ID != resource.Request().WorkspaceID || show.Workspace.State != "provisioning" {
		t.Fatalf("passive workspace description changed: %+v", show)
	}
	checkpoints := runNativeReadForTest(t, store.Root, guard, taskread.Checkpoints, taskread.CatalogRequest{}, app.Dependencies{})
	if checkpoints.Checkpoints == nil || len(*checkpoints.Checkpoints) != 0 {
		t.Fatalf("empty checkpoint inventory lost its type: %+v", checkpoints)
	}
	if after := taskfiles.Snapshot(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("inventory reconciled or repaired workspace state")
	}
}

func TestNativeReadRequiresExplicitPhysicalRoot(t *testing.T) {
	for _, args := range [][]string{
		{"task-read", "list", "--expected-root", strings.Repeat("a", 64)},
		{"native-read", "context", "--expected-root", strings.Repeat("a", 64), "--request", "-"},
	} {
		if _, err := app.ParseArguments(args); err == nil {
			t.Fatalf("implicit root accepted: %v", args)
		}
	}
}

func TestNativeReadSchedulerFailurePreservesOwnerReasonWithoutMutation(t *testing.T) {
	for _, kind := range []string{"absent", "newer"} {
		t.Run(kind, func(t *testing.T) {
			var root, guard, expected string
			if kind == "absent" {
				f := connectorfixture.Open(t)
				root, guard, expected = f.Store.Root, f.RootToken, "scheduler_not_initialized"
			} else {
				root, _, _ = schedulefixture.New(t)
				guard, expected = enableNativeReadRoot(t, root), "scheduler_newer_schema"
				setFutureSchedulerVersion(t, root)
			}
			before := taskfiles.Snapshot(t, root)
			failure := runNativeSchedulerFailure(t, root, guard, taskread.Schedules, taskread.CatalogRequest{Limit: 1})
			if failure.ReasonCode != expected || failure.NextAction != "stop_and_report" {
				t.Fatalf("scheduler owner reason was lost: %+v", failure)
			}
			if after := taskfiles.Snapshot(t, root); !reflect.DeepEqual(before, after) {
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

func runNativeSchedulerFailure(t *testing.T, root, guard string, operation taskread.CatalogOperation, request taskread.CatalogRequest) *failureview.Failure {
	t.Helper()
	return refusedNativeRead(t, root, guard, operation, request, app.Dependencies{}).Failure
}

func refusedNativeRead(t *testing.T, root, guard string, operation taskread.CatalogOperation, request taskread.CatalogRequest, deps app.Dependencies) controlresponse.Envelope {
	t.Helper()
	var stdout, stderr bytes.Buffer
	request.Version = 1
	data, err := controlrecord.MarshalCanonical(request)
	if err != nil {
		t.Fatal(err)
	}
	deps.Input = bytes.NewReader(data)
	code := app.RunContext(t.Context(), []string{"native-read", string(operation), "--root", root, "--expected-root", guard, "--request", "-", "--json"}, &stdout, &stderr, deps)
	var response controlresponse.Envelope
	if err := readresponse.Decode(stdout.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if code != 1 || response.NativeRead != nil || response.Failure == nil {
		t.Fatalf("refused native-read %s fabricated metadata: exit=%d %+v", operation, code, response)
	}
	return response
}

func TestNativeReadMissingSchedulerRecordIsNotAnUninitializedDatabase(t *testing.T) {
	for _, operation := range []taskread.CatalogOperation{taskread.Schedule, taskread.ScheduleExecution} {
		t.Run(string(operation), func(t *testing.T) {
			root, _, _ := schedulefixture.New(t)
			guard := enableNativeReadRoot(t, root)
			before := taskfiles.Snapshot(t, root)
			failure := runNativeSchedulerFailure(t, root, guard, operation, taskread.CatalogRequest{ID: strings.Repeat("f", 32)})
			if failure.ReasonCode != "scheduler_record_not_found" || failure.Code != "observation_failed" || failure.NextAction != "stop_and_report" {
				t.Fatalf("missing record misreported store initialization: %+v", failure)
			}
			if after := taskfiles.Snapshot(t, root); !reflect.DeepEqual(before, after) {
				t.Fatal("missing scheduler record read changed initialized metadata")
			}
		})
	}
}

// A Team catalog that cannot be used is described only by what its owner knows:
// neither its version nor the request explains any of these files.
func TestAnUnusableTeamCatalogSaysWhatIsKnown(t *testing.T) {
	f := connectorfixture.Open(t)
	refused := "does not accept the Team catalog file as a catalog that it can use. Keep the file"
	for name, test := range map[string]struct{ change, want string }{
		"another journal mode": {"PRAGMA journal_mode = WAL", refused},
		"another program":      {"PRAGMA application_id = 7", refused},
		"changed schema":       {"CREATE TABLE extra (id TEXT)", refused},
		"rewritten Team":       {"UPDATE teams SET definition = CAST(CAST(definition AS TEXT) || ' ' AS BLOB)", "does not accept a Team that the catalog holds"},
	} {
		t.Run(name, func(t *testing.T) {
			source := teamcli.Source(t)
			deps := app.Dependencies{Environment: source.Environment, TeamCatalogPath: source.Path}
			invoke := func(args []string, input io.Reader, stdout, stderr io.Writer) int {
				cli := deps
				cli.Input = input
				return app.Run(args, stdout, stderr, cli)
			}
			exit, registered := teamcli.Run(t, invoke, teamfixture.Definition, "register", "--scope", "user", "--definition", "-")
			teamcli.RequireMutation(t, exit, registered, "register", 1)
			database, err := sql.Open("sqlite", source.Path)
			if err != nil {
				t.Fatal(err)
			}
			_, err = database.ExecContext(t.Context(), test.change)
			if err = errors.Join(err, database.Close()); err != nil {
				t.Fatal(err)
			}
			response := refusedNativeRead(t, f.Store.Root, f.RootToken, taskread.Team, taskread.CatalogRequest{TeamID: registered.Mutation.Reference.TeamID, Scope: "user"}, deps)
			if response.Failure.Code != "observation_failed" || !strings.Contains(response.Error, test.want) {
				t.Fatalf("%+v %q", *response.Failure, response.Error)
			}
		})
	}
}

// A healthy root that lacks the target says which target is missing. It never
// suggests damaged records or a fault of the disk.
func TestARefusedCatalogReadNamesWhatIsMissing(t *testing.T) {
	f := connectorfixture.Open(t)
	source, cwd, project := teamcli.Project(t)
	deps := app.Dependencies{Environment: source.Environment, TeamCatalogPath: source.Path}
	invoke := func(args []string, input io.Reader, stdout, stderr io.Writer) int {
		cli := deps
		cli.Input = input
		return app.Run(args, stdout, stderr, cli)
	}
	exit, registered := teamcli.Run(t, invoke, teamfixture.Definition, "register", "--scope", "user", "--definition", "-")
	teamcli.RequireMutation(t, exit, registered, "register", 1)
	workspace := resourcefixture.NewResourceInStore(t, f.Store).Request().WorkspaceID
	id := strings.Repeat("f", 32)
	for name, test := range map[string]struct {
		operation taskread.CatalogOperation
		request   taskread.CatalogRequest
		code      string
		want      string
	}{
		"schedules":      {taskread.Schedules, taskread.CatalogRequest{}, "observation_failed", "This state root has no saved schedules"},
		"workspace":      {taskread.Workspace, taskread.CatalogRequest{ID: id}, "observation_failed", "no managed workspace with ID " + id},
		"operation":      {taskread.Workspace, taskread.CatalogRequest{ID: workspace, OperationID: id}, "observation_failed", "no workspace operation with ID " + id},
		"checkpoint":     {taskread.Checkpoint, taskread.CatalogRequest{ID: id}, "observation_failed", "no checkpoint with ID " + id},
		"team":           {taskread.Team, taskread.CatalogRequest{TeamID: "absent", Scope: "user"}, "observation_failed", "has no such Team"},
		"another root":   {taskread.Workspaces, taskread.CatalogRequest{}, "root_mismatch", "not the one that --expected-root names"},
		"unknown folder": {taskread.Team, taskread.CatalogRequest{Cwd: cwd + "/none", ProjectRoot: project, TeamID: "review", Scope: "project"}, "observation_failed", "This Team read did not complete. Run delegate teams list --json"},
	} {
		t.Run(name, func(t *testing.T) {
			guard := f.RootToken
			if test.code == "root_mismatch" {
				guard = strings.Repeat("a", 64)
			}
			response := refusedNativeRead(t, f.Store.Root, guard, test.operation, test.request, deps)
			if response.Failure.Code != test.code || !strings.Contains(response.Error, test.want) || strings.Contains(response.Error, cwd) {
				t.Fatalf("%+v %q", *response.Failure, response.Error)
			}
		})
	}
}
