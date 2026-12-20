package project_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/projectfixture"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/scopedcmd"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/tracefixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"

	"golang.org/x/sys/unix"
)

type connectorCwdIdentity struct {
	Device uint64 `json:"device"`
	Inode  uint64 `json:"inode"`
}

func connectorCwdStat(path string) (identity connectorCwdIdentity, resultErr error) {
	directory, err := os.Open(path)
	if err != nil {
		return identity, err
	}
	defer func() { resultErr = errors.Join(resultErr, directory.Close()) }()
	var held unix.Stat_t
	if err = unix.Fstat(int(directory.Fd()), &held); err != nil {
		return identity, err
	}
	if held.Mode&unix.S_IFMT != unix.S_IFDIR {
		return identity, errors.New("cwd probe did not open a directory")
	}
	return connectorCwdIdentity{Device: uint64(held.Dev), Inode: uint64(held.Ino)}, nil
}

// The controlled provider's first filesystem operation observes its actual cwd.
// It writes outside either project, drains stdin and exits without descendants.
func TestConnectorCwdHelper(t *testing.T) {
	evidence := os.Getenv("DELEGATE_CONNECTOR_CWD_EVIDENCE")
	if evidence == "" {
		return
	}
	identity, err := connectorCwdStat(".")
	if err == nil {
		var data []byte
		data, err = json.Marshal(identity)
		if err == nil {
			err = os.WriteFile(evidence, data, 0o600)
		}
	}
	if err == nil {
		_, err = io.Copy(os.Stdout, os.Stdin)
	}
	if err != nil {
		os.Exit(31)
	}
	os.Exit(0)
}

func connectorCwdTask(t *testing.T, guarded bool) (*taskdir.TaskDir, *taskdir.StartPermit, execution.Plan, string) {
	t.Helper()
	return connectorCwdTaskBinding(t, guarded, false)
}

func connectorCwdTaskBinding(t *testing.T, guarded, pathBinding bool) (*taskdir.TaskDir, *taskdir.StartPermit, execution.Plan, string) {
	t.Helper()
	directory, plan, evidence := connectorCwdPreparedTaskBinding(t, guarded, pathBinding)
	permit, err := directory.PrepareStart(0)
	runfixture.Require(t, err)
	t.Cleanup(func() { runfixture.Require(t, permit.Release()) })
	return directory, permit, plan, evidence
}

func connectorCwdPreparedTaskBinding(t *testing.T, guarded, pathBinding bool) (*taskdir.TaskDir, execution.Plan, string) {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	runfixture.Require(t, err)
	t.Cleanup(func() { runfixture.Require(t, store.Close()) })
	parent, err := filepath.EvalSymlinks(t.TempDir())
	runfixture.Require(t, err)
	cwd := filepath.Join(parent, "project")
	runfixture.Require(t, os.Mkdir(cwd, 0o700))
	executable, err := os.Executable()
	runfixture.Require(t, err)
	executable, err = filepath.EvalSymlinks(executable)
	runfixture.Require(t, err)
	id, err := randomid.NewTaskID()
	runfixture.Require(t, err)
	brief := []byte("literal cwd probe\n")
	config := taskrequest.TaskConfig{Permission: "read-only", Budget: "20s"}
	request := &taskspec.TaskRecord{SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: id, Provider: "fixture:test", Mode: "read-only", CanonicalCwd: cwd, RequestedConfig: config, BudgetNanos: int64(20 * time.Second), BriefSHA256: taskdigest.ComputeSHA256(brief), BriefLength: int64(len(brief))}
	if guarded {
		if pathBinding {
			connectorPathCwdBind(t, store, request)
		} else {
			connectorCwdBind(t, store, request)
		}
	}
	meta := &taskmeta.MetaRecord{SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: id, RequestedConfig: config, EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("execution-test"))}, Containment: "fixture-only", Approval: "never", ProviderExecutable: executable, ProviderVersion: "fixture-v1", PublisherBuild: "test-build", PublisherVersion: "test", Predicate: predicateref.FixturePredicateRef(), SupervisorConfig: supervisorref.SupervisorRef{ConfigPath: "/fake/pueue.yml", ConfigDigest: taskdigest.ComputeSHA256([]byte("pueue")), Endpoint: "/fake/socket", ObservedVersion: "fixture-v1"}, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	evidence := filepath.Join(t.TempDir(), "actual-cwd.json")
	plan := execution.Plan{Executable: executable, Arguments: []string{"-test.run=^TestConnectorCwdHelper$"}, Directory: cwd, Environment: append(os.Environ(), "DELEGATE_CONNECTOR_CWD_EVIDENCE="+evidence), Predicate: predicateref.FixturePredicateRef()}
	directory, err := store.CreateTaskContext(t.Context(), id, request, brief, meta)
	runfixture.Require(t, err)
	t.Cleanup(func() { runfixture.Require(t, directory.Close()) })
	return directory, plan, evidence
}

func connectorCwdBind(t *testing.T, store *taskdir.Store, request *taskspec.TaskRecord) {
	t.Helper()
	runfixture.Require(t, store.EnableConnectorContext(t.Context(), true))
	root, err := store.RootTokenContext(t.Context())
	runfixture.Require(t, err)
	_, err = store.OriginBarrierContext(t.Context(), "gateway", "recovery", "", "generation", root)
	runfixture.Require(t, err)
	inventory, err := store.OriginInventoryContext(t.Context(), "gateway", "generation", "", 10, root)
	runfixture.Require(t, err)
	_, err = store.OriginReopenContext(t.Context(), "gateway", "recovery", "generation", inventory.CompletenessReceipt, root)
	runfixture.Require(t, err)
	project, err := projectdir.Observe(t.Context(), request.CanonicalCwd)
	runfixture.Require(t, err)
	request.ConnectorContext = &taskconnector.ConnectorContext{RootToken: root, Project: project}
	request.Origin = &taskorigin.GatewayOrigin{GatewayID: "gateway", AdmissionGeneration: "generation", OperationID: request.TaskID, PrincipalRef: "principal", GatewayRequestSHA256: taskdigest.ComputeSHA256([]byte("cwd-probe"))}
}

func TestConnectorExecutionDoesNotRebindProjectAfterPermit(t *testing.T) {
	for _, phase := range []string{"preflight", "native_start"} {
		t.Run(phase, func(t *testing.T) { assertConnectorCwdNotRebound(t, phase) })
	}
}

type connectorCwdReplacement struct {
	phase         string
	path          string
	err           error
	starts, waits atomic.Int32
}

func (r *connectorCwdReplacement) replace() error {
	if r.err = os.Rename(r.path, r.path+"-moved"); r.err != nil {
		return r.err
	}
	r.err = os.Mkdir(r.path, 0o700)
	return r.err
}

func (r *connectorCwdReplacement) preflight(execution.PreflightScope) error {
	if r.phase == "preflight" {
		return r.replace()
	}
	return nil
}

func (r *connectorCwdReplacement) start(command *exec.Cmd) error {
	if r.phase == "native_start" {
		if err := r.replace(); err != nil {
			return err
		}
	}
	r.starts.Add(1)
	return command.Start()
}

func (r *connectorCwdReplacement) wait(command *exec.Cmd) error {
	r.waits.Add(1)
	return command.Wait()
}

func assertConnectorCwdNotRebound(t *testing.T, phase string) {
	t.Helper()
	directory, permit, plan, evidence := connectorCwdTask(t, true)
	original, err := connectorCwdStat(plan.Directory)
	runfixture.Require(t, err)
	swap := &connectorCwdReplacement{phase: phase, path: plan.Directory}
	result := execution.Run(directory, permit, plan, execution.Options{
		Lifetime:  &projectfixture.Gate{Runner: plan.Executable},
		Preflight: swap.preflight,
		Hooks:     execution.Hooks{Start: swap.start, Wait: swap.wait},
	})
	runfixture.Require(t, swap.err)
	data, readErr := os.ReadFile(evidence)
	if errors.Is(readErr, os.ErrNotExist) {
		if swap.starts.Load() != swap.waits.Load() || swap.starts.Load() > 1 {
			t.Fatalf("refused provider wrapper was not joined: Start=%d Wait=%d", swap.starts.Load(), swap.waits.Load())
		}
		if result.Outcome != nil && result.Outcome.Verdict == task.VerdictCommitted {
			t.Fatal("replacement refusal published accepted output")
		}
		if result.Error == nil && (result.Outcome == nil || result.Outcome.Verdict != task.VerdictRejected) {
			t.Fatal("unlaunched guarded provider has no explicit refusal")
		}
		return
	}
	runfixture.Require(t, readErr)
	runfixture.AssertSuccess(t, result)
	if swap.starts.Load() != 1 || swap.waits.Load() != 1 {
		t.Fatalf("provider Start/Wait ownership = %d/%d, want 1/1", swap.starts.Load(), swap.waits.Load())
	}
	var observed connectorCwdIdentity
	runfixture.Require(t, json.Unmarshal(data, &observed))
	if observed != original {
		t.Fatalf("guarded provider executed in replacement project: actual=%+v, admitted=%+v", observed, original)
	}
}

func TestConnectorExecutionUnchangedProjectSealsAfterWorkCancellation(t *testing.T) {
	directory, permit, plan, evidence := connectorCwdTask(t, true)
	want, err := connectorCwdStat(plan.Directory)
	runfixture.Require(t, err)
	lifetime := &projectfixture.Gate{Runner: plan.Executable}
	runfixture.AssertSuccess(t, execution.Run(directory, permit, plan, execution.Options{Lifetime: lifetime}))
	data, err := os.ReadFile(evidence)
	runfixture.Require(t, err)
	var got connectorCwdIdentity
	runfixture.Require(t, json.Unmarshal(data, &got))
	if got != want {
		t.Fatalf("guarded provider cwd = %+v, want %+v", got, want)
	}
}

func TestConnectorExecutionRefusesUnsupportedLifetimeBeforePreflight(t *testing.T) {
	for _, lifetime := range []execution.Lifetime{nil, lifetimefixture.Recording{Events: &tracefixture.Log{}}} {
		directory, permit, plan, evidence := connectorCwdTask(t, true)
		preflights, starts := 0, 0
		result := execution.Run(directory, permit, plan, execution.Options{
			Lifetime:  lifetime,
			Preflight: func(execution.PreflightScope) error { preflights++; return nil },
			Hooks:     execution.Hooks{Start: func(*exec.Cmd) error { starts++; return errors.New("unexpected launch") }},
		})
		if !errors.Is(result.Error, task.ErrInvalidPermit) || starts != 0 || preflights != 0 || result.Outcome != nil {
			t.Fatalf("unsupported lifetime reached guarded work: starts=%d preflights=%d result=%+v", starts, preflights, result)
		}
		if _, err := os.Stat(evidence); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unsupported lifetime reached provider:", err)
		}
	}
}

type connectorProjectRestoreObserver struct {
	permit   *taskdir.StartPermit
	path     string
	observed error
}

func (*connectorProjectRestoreObserver) Observe([]byte) {}
func (o *connectorProjectRestoreObserver) Complete() error {
	if err := os.Rename(o.path, o.path+"-moved"); err != nil {
		return err
	}
	if err := os.Mkdir(o.path, 0o700); err != nil {
		return err
	}
	o.observed = o.permit.RunnerLease().ValidateProject(context.Background())
	return errors.Join(o.observed, os.Remove(o.path), os.Rename(o.path+"-moved", o.path))
}

func TestConnectorObservedMismatchCannotSealAfterProjectRestoration(t *testing.T) {
	directory, permit, plan, _ := connectorCwdTask(t, true)
	observer := &connectorProjectRestoreObserver{permit: permit, path: plan.Directory}
	result := execution.Run(directory, permit, plan, execution.Options{Lifetime: &projectfixture.Gate{Runner: plan.Executable}, Identity: observer})
	if !errors.Is(observer.observed, taskfault.ErrIdentityMismatch) || !errors.Is(result.Error, taskfault.ErrIdentityMismatch) || result.Outcome != nil {
		t.Fatalf("restoration cleared observed project mismatch: observed=%v result=%+v", observer.observed, result)
	}
	if _, err := os.Stat(plan.Directory + "-moved"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("original project was not restored:", err)
	}
}

func TestConnectorPreflightUsesProjectPortOnlyForMatchingCwd(t *testing.T) {
	for _, matching := range []bool{true, false} {
		t.Run(map[bool]string{true: "project", false: "maintenance"}[matching], func(t *testing.T) {
			assertConnectorPreflightProjectPort(t, matching)
		})
	}
}

func assertConnectorPreflightProjectPort(t *testing.T, matching bool) {
	t.Helper()
	directory, permit, plan, _ := connectorCwdTask(t, true)
	preflightCwd := plan.Directory
	wantProject, wantOrdinary := int32(2), int32(0)
	if !matching {
		var err error
		preflightCwd, err = filepath.EvalSymlinks(t.TempDir())
		runfixture.Require(t, err)
		wantProject, wantOrdinary = 1, 1
	}
	want, err := connectorCwdStat(preflightCwd)
	runfixture.Require(t, err)
	marker := filepath.Join(t.TempDir(), "preflight.json")
	lifetime := &projectfixture.Gate{Runner: plan.Executable}
	result := execution.Run(directory, permit, plan, execution.Options{Lifetime: lifetime, Preflight: func(scope execution.PreflightScope) error {
		command := exec.Command(plan.Executable, "-test.run=^TestConnectorCwdHelper$")
		command.Dir = preflightCwd
		command.Env = append(append([]string{}, plan.Environment...), "DELEGATE_CONNECTOR_CWD_EVIDENCE="+marker)
		return scopedcmd.Run(scope, command, scopedcmd.Hooks{})
	}})
	runfixture.AssertSuccess(t, result)
	if lifetime.ProjectStarts() != wantProject || lifetime.OrdinaryStarts() != wantOrdinary {
		t.Fatalf("preflight lifetime ports: project=%d ordinary=%d, want %d/%d", lifetime.ProjectStarts(), lifetime.OrdinaryStarts(), wantProject, wantOrdinary)
	}
	data, err := os.ReadFile(marker)
	runfixture.Require(t, err)
	var got connectorCwdIdentity
	runfixture.Require(t, json.Unmarshal(data, &got))
	if got != want {
		t.Fatalf("preflight cwd = %+v, want %+v", got, want)
	}
}

func TestConnectorChildGuardRefusalCannotAcceptAfterPathRestoration(t *testing.T) {
	directory, permit, plan, marker := connectorCwdTask(t, true)
	var starts, waits atomic.Int32
	var restoreErr error
	result := execution.Run(directory, permit, plan, execution.Options{Lifetime: &projectfixture.Gate{Runner: plan.Executable}, Hooks: execution.Hooks{
		Start: func(command *exec.Cmd) error {
			if err := os.Rename(plan.Directory, plan.Directory+"-moved"); err != nil {
				return err
			}
			if err := os.Mkdir(plan.Directory, 0o700); err != nil {
				return err
			}
			starts.Add(1)
			return command.Start()
		},
		Wait: func(command *exec.Cmd) error {
			waitErr := command.Wait()
			waits.Add(1)
			restoreErr = errors.Join(os.Remove(plan.Directory), os.Rename(plan.Directory+"-moved", plan.Directory))
			return waitErr
		},
	}})
	runfixture.Require(t, restoreErr)
	runfixture.Require(t, errors.Join(result.Error, result.CleanupError, result.ReceiptError, result.StopError))
	if starts.Load() != 1 || waits.Load() != 1 || result.Outcome == nil || result.Outcome.Verdict != task.VerdictRejected {
		t.Fatalf("child-only refusal was not retained after restoration: Start=%d Wait=%d result=%+v", starts.Load(), waits.Load(), result)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("refused child executed provider:", err)
	}
}

func TestConnectorCwdProbeObservesUnchangedProject(t *testing.T) {
	directory, permit, plan, evidence := connectorCwdTask(t, false)
	want, err := connectorCwdStat(plan.Directory)
	runfixture.Require(t, err)
	runfixture.AssertSuccess(t, execution.Run(directory, permit, plan, execution.Options{}))
	data, err := os.ReadFile(evidence)
	runfixture.Require(t, err)
	var got connectorCwdIdentity
	runfixture.Require(t, json.Unmarshal(data, &got))
	if got != want {
		t.Fatalf("controlled provider cwd = %+v, want %+v", got, want)
	}
}
