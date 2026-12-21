package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
	"github.com/hishamkaram/delegation-layer/internal/testutil/socketfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/runnerqueue"

	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestDispatchExistingRefreshesProfileBeforeSubmission(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)

	var profileCalls int
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), PrepareProfile: func(taskspec.TaskRecord) (PreparedProfile, error) {
		profileCalls++
		profile := fixtureturn.ExecutionProfile(req, "/tmp/app-provider", nil)
		profile.Effective.Digest = taskdigest.ComputeSHA256([]byte("changed-policy"))
		return profile, nil
	}}
	result := dispatch(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: req.TaskID, Provider: req.Provider, Cwd: req.CanonicalCwd, Config: req.RequestedConfig, BriefBytes: []byte("brief")}}, deps)
	if result.code != 2 || !errors.Is(result.err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("changed profile was admitted: %+v", result)
	}
	if profileCalls != 1 {
		t.Fatalf("profile was refreshed %d times before retry submission", profileCalls)
	}
	if _, err := td.ReadSubmission(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("profile refusal created admission authority: %v", err)
	}
}

func TestRunRunnerRefreshesProfileAfterSupervisorReconcile(t *testing.T) {
	fixture := newRunnerRefreshFixture(t)
	defer fixture.close(t)
	recordRunnerSupervisorReceipt(t, fixture, 7)

	var profileCalls int
	providerStarted := false
	deps := Dependencies{
		ResourceChecker: resourcecheck.Clear(),
		PrepareProfile: func(taskspec.TaskRecord) (PreparedProfile, error) {
			profileCalls++
			profile := fixture.profile()
			if profileCalls == 2 {
				if _, err := os.Stat(filepath.Join(fixture.td.Dir, "provider.start")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("final profile refresh ran after start intent was prepared: %v", err)
				}
				profile.Effective.Digest = taskdigest.ComputeSHA256([]byte("changed-policy"))
			}
			return profile, nil
		},
		SupervisorOptions: pueue.Options{Environment: fixture.environment},
		ExecutionHooks: execution.Hooks{Start: func(*exec.Cmd) error {
			providerStarted = true
			return errors.New("provider launch reached test guard")
		}},
	}
	result := runRunner(runnerargs.Values{Root: fixture.store.Root, TaskID: fixture.req.TaskID}, deps)
	if result.code != 2 || !errors.Is(result.err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("changed profile crossed prelaunch boundary: %+v", result)
	}
	if profileCalls != 2 {
		t.Fatalf("profile refresh count=%d, want initial and final checks", profileCalls)
	}
	if providerStarted {
		t.Fatal("provider start hook ran after final profile mismatch")
	}
	for _, name := range []string{"provider.start", "provider.started.json", "provider.exit", "outcome.json"} {
		if _, err := os.Stat(filepath.Join(fixture.td.Dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("runner created %s after profile mismatch: %v", name, err)
		}
	}
}

func TestRunRunnerRefreshesProfileAtProcessStartBoundary(t *testing.T) {
	fixture := newRunnerRefreshFixture(t)
	defer fixture.close(t)
	recordRunnerSupervisorReceipt(t, fixture, 7)

	var profileCalls int
	providerStarted := false
	deps := Dependencies{
		ResourceChecker: resourcecheck.Clear(),
		PrepareProfile: func(taskspec.TaskRecord) (PreparedProfile, error) {
			profileCalls++
			profile := fixture.profile()
			if profileCalls == 3 {
				if _, err := os.Stat(filepath.Join(fixture.td.Dir, "provider.start")); err != nil {
					t.Fatalf("start-boundary profile refresh ran before start intent was prepared: %v", err)
				}
				profile.Effective.Digest = taskdigest.ComputeSHA256([]byte("changed-policy"))
			}
			return profile, nil
		},
		SupervisorOptions: pueue.Options{Environment: fixture.environment},
		ExecutionHooks: execution.Hooks{Start: func(*exec.Cmd) error {
			providerStarted = true
			return errors.New("provider launch reached test guard")
		}},
	}
	result := runRunner(runnerargs.Values{Root: fixture.store.Root, TaskID: fixture.req.TaskID}, deps)
	if result.code != 0 || result.err != nil || result.response.Outcome == nil || result.response.Publication != task.PublicationRejected.String() {
		t.Fatalf("changed profile was not sealed as a start refusal: %+v", result)
	}
	if profileCalls != 3 {
		t.Fatalf("profile refresh count=%d, want pre-admission, reconciliation, and start-boundary checks", profileCalls)
	}
	if providerStarted {
		t.Fatal("provider start hook ran after final profile mismatch")
	}
	inspection, err := fixture.td.Inspect()
	if err != nil {
		t.Fatal(err)
	}
	if !inspection.StartExists || !inspection.SealExists || !inspection.OutcomeExists || inspection.StartedExists {
		t.Fatalf("start-boundary refusal left incomplete evidence: %+v", inspection)
	}
}

type runnerRefreshFixture struct {
	retain             bool
	base               string
	store              *taskdir.Store
	td                 *taskdir.TaskDir
	req                *taskspec.TaskRecord
	supervisor         *pueue.Client
	environment        []string
	providerExecutable string
}

// runnerRefreshOptions names the few admitted-record choices a runner fixture
// may vary. ProviderScript, when set, becomes the admitted provider executable;
// the zero value keeps /usr/bin/true. Environment and EnvironmentRecorded are
// the task's saved launch scope.
type runnerRefreshOptions struct {
	ProviderScript      string
	Environment         []string
	EnvironmentRecorded bool
}

func newRunnerRefreshFixture(t *testing.T) *runnerRefreshFixture {
	t.Helper()
	return newRunnerRefreshFixtureWith(t, runnerRefreshOptions{})
}

func newRunnerRefreshFixtureWith(t *testing.T, options runnerRefreshOptions) *runnerRefreshFixture {
	t.Helper()
	fixture := &runnerRefreshFixture{}
	directory, err := socketfixture.Acquire("dl-runner-")
	if err != nil {
		t.Fatal(err)
	}
	base := directory.Path()
	fixture.base = base
	t.Cleanup(func() {
		fixture.close(t)
		if fixture.retain {
			t.Errorf("retained runner fixture %s after incomplete cleanup", fixture.base)
		}
		if cleanupErr := directory.Finish(!fixture.retain); cleanupErr != nil {
			t.Error(cleanupErr)
		}
	})
	supervisorExecutable := filepath.Join(base, "pueue")
	configPath := filepath.Join(base, "pueue.json")
	statusPath := filepath.Join(base, "status.json")
	runnerqueue.Configure(t, supervisorExecutable, configPath, statusPath, base)
	environment := append(os.Environ(), "RUNNER_STATUS_PATH="+statusPath)
	supervisor, err := pueue.Bind(context.Background(), supervisorExecutable, configPath, pueue.Options{Environment: environment, WaitForPendingClose: true})
	fixture.supervisor = supervisor
	if err != nil {
		t.Fatal(err)
	}
	store, err := taskdir.InitStore(filepath.Join(base, "state"))
	fixture.store = store
	if err != nil {
		t.Fatal(err)
	}
	cwd := filepath.Join(base, "workspace")
	if err = os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	brief := []byte("brief")
	id := strings.Repeat("8", 32)
	requested := taskrequest.TaskConfig{Permission: "read-only", Budget: "1m0s"}
	req := &taskspec.TaskRecord{SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: id, Provider: "fixture:test", Mode: "read-only", CanonicalCwd: cwd, RequestedConfig: requested, BudgetNanos: int64(time.Minute), BriefSHA256: taskdigest.ComputeSHA256(brief), BriefLength: int64(len(brief))}
	digest := taskdigest.ComputeSHA256([]byte("runner-profile"))
	providerExecutable, err := filepath.EvalSymlinks("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	if options.ProviderScript != "" {
		providerExecutable = filepath.Join(base, "provider")
		if err = os.WriteFile(providerExecutable, []byte(options.ProviderScript), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	meta := &metarecord.MetaRecord{SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: id, RequestedConfig: requested, EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: digest}, Containment: "fixture-only", Approval: "never", ProviderExecutable: providerExecutable, ProviderVersion: "fixture-v2", PublisherBuild: "app-test", PublisherVersion: "app-test", Predicate: predicateref.FixturePredicateRef(), SupervisorConfig: supervisor.Binding(), CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Environment: options.Environment, EnvironmentRecorded: options.EnvironmentRecorded}
	td, err := store.CreateTask(id, req, brief, meta)
	fixture.td = td
	if err != nil {
		t.Fatal(err)
	}
	permit, err := td.PrepareSubmission(supervisor.Binding())
	if err != nil {
		t.Fatal(err)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	runnerqueue.Running(t, statusPath, store.RootID, id, 7)
	fixture.req, fixture.environment, fixture.providerExecutable = req, environment, providerExecutable
	return fixture
}

func (f *runnerRefreshFixture) profile() PreparedProfile {
	return PreparedProfile{
		Plan:            execution.Plan{Executable: f.providerExecutable, Directory: f.req.CanonicalCwd, Predicate: predicateref.FixturePredicateRef()},
		ObservedVersion: "fixture-v2",
		Effective:       effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("runner-profile"))},
	}
}

func (f *runnerRefreshFixture) close(t *testing.T) {
	t.Helper()
	var err error
	if f.td != nil {
		err = errors.Join(err, f.td.Close())
	}
	if f.supervisor != nil {
		err = errors.Join(err, f.supervisor.Close())
	}
	if f.store != nil {
		err = errors.Join(err, f.store.Close())
	}
	if err != nil {
		f.retain = true
		t.Error(err)
	}
}
