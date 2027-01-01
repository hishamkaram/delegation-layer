package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	lineagefixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/lineage"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preflightcase"
	probeprogram "github.com/hishamkaram/delegation-layer/internal/app/testsupport/probeinstall/program"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskentries"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	schedulecontract "github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	schedulerequest "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/request"
	schedulerruntime "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

const startInProgressAdvice = "Another command is still starting the supervisor for this state root. Run the same command again."

// startingSupervisor is a root whose supervisor another command is starting for
// longer than this command waits.
func startingSupervisor(t *testing.T) (string, Dependencies) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "state")
	store, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	rootID := store.RootID
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	client, daemon := filepath.Join(base, "installed", "pueue"), filepath.Join(base, "installed", "pueued")
	probeprogram.Pair(t, rootID, client, daemon)
	routing := failingOwnerRouting{err: startcontention.InProgress(task.ErrLockBusy)}
	return root, Dependencies{ResourceChecker: resourcecheck.Clear(), InitialSupervisorExecutable: client, ownerRouting: routing, Environment: []string{}}
}

func runJSON(t *testing.T, args []string, deps Dependencies) (controlresponse.Envelope, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(append(args, "--json"), &stdout, &stderr, deps)
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("decode: %v stdout=%s stderr=%s", err, &stdout, &stderr)
	}
	return response, code
}

func TestDispatchDuringAnotherStartAdvisesRetry(t *testing.T) {
	for stage, extra := range map[string][]string{"start-supervisor": nil, "prepare-workspace": {"--isolation", "git-worktree"}} {
		t.Run(stage, func(t *testing.T) {
			root, deps := startingSupervisor(t)
			cwd := lineagefixture.New(t).Main
			brief := filepath.Join(t.TempDir(), "brief.md")
			testfile.Write(t, brief, []byte("bounded task"))
			provider := &preflightcase.Fixture{}
			deps.Catalog = preflightcase.Catalog(t, provider.Candidate)
			deps.Environment = os.Environ()
			deps.RunnerExecutable = applaunch.Executable(t)
			args := append([]string{"--root", root, "dispatch", "--provider", "fixture:preflight", "--cwd", cwd, "--brief", brief, "--permission", "read-only", "--budget", "1m"}, extra...)
			response, code := runJSON(t, args, deps)
			failure := response.Failure
			if code != 1 || response.TaskRecord != "not_created" || failure == nil {
				t.Fatalf("code %d response %+v", code, response)
			}
			if failure.Code != "supervisor_setup_failed" || failure.Stage != stage || failure.ReasonCode != "supervisor_start_in_progress" || failure.NextAction != "retry_later" || failure.RetryAfterSeconds != 0 {
				t.Fatalf("failure = %+v", failure)
			}
			if !strings.Contains(response.Error, startInProgressAdvice) {
				t.Fatalf("error = %q", response.Error)
			}
			if entries := taskentries.List(t, root); len(entries) != 0 {
				t.Fatalf("refusal created task entries: %v", entries)
			}
		})
	}
}

func TestEnsureOwnerDuringAnotherStartAdvisesRetry(t *testing.T) {
	root, deps := startingSupervisor(t)
	response, code := runJSON(t, []string{"--root", root, "supervisor", "ensure-owner"}, deps)
	requireControlRetry(t, response, code, "ensure-owner")
}

// An initialized root takes the migrate path, whose later diagnostic would
// otherwise replace the advice with its own.
func TestMigrateDuringAnotherStartAdvisesRetry(t *testing.T) {
	root, deps := startingSupervisor(t)
	if err := os.Mkdir(filepath.Dir(supervisorroot.ConfigPath(root)), 0o700); err != nil {
		t.Fatal(err)
	}
	response, code := runJSON(t, []string{"--root", root, "supervisor", "migrate"}, deps)
	requireControlRetry(t, response, code, "migrate")
}

func requireControlRetry(t *testing.T, response controlresponse.Envelope, code int, action string) {
	t.Helper()
	control := response.SupervisorControl
	if code != 1 || control == nil {
		t.Fatalf("code %d response %+v", code, response)
	}
	if control.Action != action || control.ReasonCode != "supervisor_start_in_progress" || control.NextAction != "retry_later" {
		t.Fatalf("control = %+v", control)
	}
	if !strings.Contains(response.Error, startInProgressAdvice) {
		t.Fatalf("error = %q", response.Error)
	}
}

// An occurrence carries a task ID that the schedule chose, so its record is
// unknown rather than absent. Its next occurrence is a new task either way.
func TestScheduledTaskDuringAnotherStartWaitsForItsNextOccurrence(t *testing.T) {
	root, deps := startingSupervisor(t)
	provider := &preflightcase.Fixture{}
	deps.Catalog = preflightcase.Catalog(t, provider.Candidate)
	deps.Environment = os.Environ()
	deps.RunnerExecutable = applaunch.Executable(t)
	deps = deps.normalized()
	store, err := taskdir.OpenReadOnlyStoreContext(t.Context(), root, deps.storeDependencies().registry())
	if err != nil {
		t.Fatal(err)
	}
	rootID := store.RootID()
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	tasks := schedulerTasks{
		root: root, rootID: rootID, arguments: Arguments{Values: commandinput.Values{Runner: deps.RunnerExecutable}},
		dependencies: deps, routing: deps.infrastructureRouting(),
	}
	definition := schedulecontract.Definition{
		DefinitionHeader: schedulecontract.DefinitionHeader{
			ScheduleID: strings.Repeat("e", 32), CreatedAt: time.Now().UTC(), Cron: "* * * * *", Timezone: "UTC",
			Request: schedulerequest.Request{
				Provider: "fixture:preflight", CanonicalCwd: lineagefixture.New(t).Main,
				Config: taskrequest.TaskConfig{Permission: "read-only", Budget: "1m"},
			},
		},
		Brief: []byte("bounded task"),
	}
	state, err := tasks.Dispatch(schedulerruntime.DispatchRequest{TaskID: strings.Repeat("f", 32), Definition: definition})
	if !startcontention.Only(err) {
		t.Fatalf("dispatch error = %v", err)
	}
	attempt := state.Attempt
	if attempt == nil || attempt.Code != "supervisor_setup_failed" || attempt.Stage != "start-supervisor" || attempt.NextAction != "wait_next_occurrence" {
		t.Fatalf("saved failure = %+v", attempt)
	}
	if state.Release == nil || state.Release.Kind != scheduleoccurrence.ReleaseNotCreated {
		t.Fatalf("occurrence still blocks its schedule: %+v", state.Release)
	}
}
