package lineage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/worktreegate"
	"github.com/hishamkaram/delegation-layer/internal/execution/scopedcmd"
	supervisorfixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspacegit "github.com/hishamkaram/delegation-layer/internal/workspace/git"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacecontainer "github.com/hishamkaram/delegation-layer/internal/workspace/resource/container"
	workspacebinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	workspaceworker "github.com/hishamkaram/delegation-layer/internal/workspaces/worker"
)

// GitRunner gives each owned Git command its own production
// launch-wrapper scope through launch, which is bound to the fixture's finite
// deadline because native scope creation takes no context. It owns no Start,
// Wait, timer or signal path; the Git boundary checks the caller context
// before every command.
type GitRunner struct{ Launch func(*exec.Cmd) error }

func (r GitRunner) Run(ctx context.Context, command *exec.Cmd) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return r.Launch(command)
}

// ErrLiveGuardian refuses an independent lineage launch while a live
// guardian owns the test process. Each native scope binds the calling process,
// so a query scope would overlap that owner. Record live observations inside
// the guardian's own launches, or query after the guardian joins.
var ErrLiveGuardian = errors.New("native fixture query refused while a live guardian owns the test process")

// Guardian is the lineage's live-owner flag. The baseline guardian
// fixture is its only writer: it sets the flag before guardian startup and
// clears it only after the guardian joins. Every lineage launch reads it.
type Guardian struct{ live atomic.Bool }

// SetActive brackets a real guardian lifetime in the baseline fixture.
// Copies of Repository consult the same owner before launching any work.
func (g *Guardian) SetActive(active bool) { g.live.Store(active) }

// Repository is one invocation-owned repository, state root and shared
// workspace container. Every path lives below the test's temporary root.
// Copies share one owner flag through the pointer.
type Repository struct {
	Scope     worktreegate.Scope
	Guardian  *Guardian
	Git       workspacegit.Git
	Root      string
	Main      string
	Store     *taskdir.Store
	Container string
}

func New(t *testing.T) Repository {
	t.Helper()
	return NewFormat(t, "sha1")
}

// NewFormat initializes the main repository with objectFormat.
func NewFormat(t *testing.T, objectFormat string) Repository {
	t.Helper()
	return NewIn(t, supervisorfixturepaths.CanonicalTempDir(t), objectFormat)
}

// NewIn initializes the lineage under root, which its caller
// owns and removes; its store root is StateRoot(root).
func NewIn(t *testing.T, root, objectFormat string) Repository {
	t.Helper()
	scope := worktreegate.New(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	t.Cleanup(cancel)
	scope.Context = ctx
	lineage := Repository{Scope: scope, Guardian: &Guardian{}, Root: root, Main: filepath.Join(root, "main")}
	lineage.Git = workspacegit.Git{Runner: GitRunner{Launch: lineage.Launch}}
	if err := os.Mkdir(lineage.Main, 0o700); err != nil {
		t.Fatal(err)
	}
	lineage.GitIn(t, lineage.Main, "init", "--quiet", "--object-format="+objectFormat)
	Write(t, filepath.Join(lineage.Main, "tracked.txt"), "base\n")
	Write(t, filepath.Join(lineage.Main, "removed.txt"), "remove me\n")
	lineage.GitIn(t, lineage.Main, "add", "-A")
	lineage.Commit(t, lineage.Main, "base")
	lineage.Store = OpenStore(t, StateRoot(root))
	lineage.Container = workspacecontainer.Path(lineage.Store.Root, lineage.Store.RootID)
	return lineage
}

func StateRoot(root string) string { return filepath.Join(root, "state") }

func OpenStore(t *testing.T, path string) *taskdir.Store {
	t.Helper()
	store, err := taskdir.InitStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return store
}

func Write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// launch is the lineage's one native launch boundary. Each command gets its
// own production launch-wrapper scope unless a live guardian owns the process.
func (l Repository) Launch(command *exec.Cmd) error {
	if l.Guardian.live.Load() {
		return fmt.Errorf("%w: %v", ErrLiveGuardian, command.Args)
	}
	return l.Scope.Run(command, scopedcmd.Hooks{})
}

func (l Repository) GitIn(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", directory}, args...)...)
	var output, diagnostic bytes.Buffer
	command.Stdout, command.Stderr = &output, &diagnostic
	if err := l.Launch(command); err != nil {
		t.Fatalf("native Git %v: %v: %s", args, err, diagnostic.String())
	}
	return strings.TrimSuffix(output.String(), "\n")
}

// gitSucceeds reports whether an owned native Git query exits zero. Only an
// ordinary Git exit status is a false result; every other fault fails the test.
func (l Repository) GitSucceeds(t *testing.T, directory string, args ...string) bool {
	t.Helper()
	succeeded, err := l.GitExitsZero(directory, args...)
	if err != nil {
		t.Fatal(err)
	}
	return succeeded
}

// gitExitsZero returns false only for an ordinary Git exit status. An owner
// refusal or a native scope, Start, Wait, cancellation or cleanup fault is
// returned as an error.
func (l Repository) GitExitsZero(directory string, args ...string) (bool, error) {
	err := l.Launch(exec.Command("git", append([]string{"-C", directory}, args...)...))
	if err == nil {
		return true, nil
	}
	if OrdinaryExit(err) {
		return false, nil
	}
	return false, err
}

// OrdinaryExit reports whether err is only a normal process exit status.
// Every join on its single wrapper chain must hold one error; a join with
// another fault, a signal or any other leaf is an operational fault.
func OrdinaryExit(err error) bool {
	var exit *exec.ExitError
	if !errors.As(err, &exit) || !exit.Exited() {
		return false
	}
	var joined interface{ Unwrap() []error }
	for errors.As(err, &joined) {
		causes := joined.Unwrap()
		if len(causes) != 1 {
			return false
		}
		err = causes[0]
	}
	return true
}

func (l Repository) GitInput(t *testing.T, directory, input string, args ...string) {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", directory}, args...)...)
	var diagnostic bytes.Buffer
	command.Stdin, command.Stderr = strings.NewReader(input), &diagnostic
	if err := l.Launch(command); err != nil {
		t.Fatalf("native Git %v: %v: %s", args, err, diagnostic.String())
	}
}

func (l Repository) Commit(t *testing.T, directory, message string) string {
	t.Helper()
	l.GitIn(t, directory, "-c", "user.name=Delegate fixture", "-c", "user.email=fixture@example.invalid", "commit", "--quiet", "--allow-empty", "-m", message)
	return l.GitIn(t, directory, "rev-parse", "HEAD")
}

// linkedSource adds a detached linked worktree, as a parent managed workspace
// would own, at path below the shared container.
func (l Repository) LinkedSource(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	l.GitIn(t, l.Main, "worktree", "add", "--quiet", "--detach", path, "HEAD")
	return path
}

func (l Repository) Resource(t *testing.T, store *taskdir.Store, sourceCwd, container string) *workspaceresource.Resource {
	t.Helper()
	workspaceID, err := randomid.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	return l.ResourceWithID(t, store, sourceCwd, container, workspaceID)
}

func (l Repository) ResourceWithID(t *testing.T, store *taskdir.Store, sourceCwd, container, workspaceID string) *workspaceresource.Resource {
	t.Helper()
	taskID, err := randomid.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	resource, err := workspaceresource.EstablishResource(l.Scope.Context, store, registrationcontract.ResourceRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, WorkspaceID: workspaceID, TaskID: taskID,
		RequestSHA256: taskdigest.ComputeSHA256([]byte("lineage " + taskID)), SourceCwd: sourceCwd,
		Container: container, BudgetNanos: int64(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := resource.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return resource
}

func (l Repository) ProvisionedChild(t *testing.T, sourceCwd string) (*workspaceresource.Resource, registrationcontract.Registration) {
	t.Helper()
	resource := l.Resource(t, l.Store, sourceCwd, l.Container)
	if err := l.Action(t, l.Store, resource, workspace.OperationProvision); err != nil {
		t.Fatalf("provision sibling child: %v", err)
	}
	registration, err := resource.Registration(l.Scope.Context)
	if err != nil {
		t.Fatal(err)
	}
	return resource, registration
}

func (l Repository) CaptureOperation(t *testing.T, resource *workspaceresource.Resource, subject usecontract.Subject) *workspaceoperation.Operation {
	t.Helper()
	operationID, err := randomid.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	digest := taskdigest.ComputeSHA256([]byte("capture " + operationID))
	operation, err := workspaceoperation.OpenOperation(l.Scope.Context, l.Store, workspace.OperationRequest{
		SchemaVersion: task.SchemaVersion, RootID: l.Store.RootID, OperationID: operationID, WorkspaceID: resource.Request().WorkspaceID,
		Kind: workspace.OperationCapture, Subject: subject, Deadline: time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano),
		WorkerExecutable: "/fixture/delegate-run", WorkerSHA256: digest,
		Supervisor: supervisorfixturegeneration.ContinuationSupervisorRef(l.Store.Root, digest, "unix:/fixture/pueue.sock"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return operation
}

func (l Repository) Capture(t *testing.T, resource *workspaceresource.Resource, subject usecontract.Subject) capturecontract.CaptureCandidate {
	t.Helper()
	operation := l.CaptureOperation(t, resource, subject)
	if _, err := l.RunOperation(operation, os.Environ()); err != nil {
		t.Fatalf("capture: %v", err)
	}
	candidate, err := resource.CaptureCandidate(l.Scope.Context, operation.Request().OperationID)
	if err != nil {
		t.Fatal(err)
	}
	return candidate
}

func Subject(label string) usecontract.Subject {
	return usecontract.Subject{Kind: usecontract.SubjectOperation, ID: strings.Repeat("9", 32), SHA256: taskdigest.ComputeSHA256([]byte(label))}
}

func (l Repository) OwnedRefs(t *testing.T, resource *workspaceresource.Resource) string {
	t.Helper()
	return l.GitIn(t, l.Main, "for-each-ref", "--format=%(refname) %(objectname)", "refs/delegate/"+l.Store.RootID+"/workspaces/"+resource.Request().WorkspaceID+"/")
}

// runOperation exercises the public worker boundary in the fixture's real native scope.
func (l Repository) RunOperation(operation *workspaceoperation.Operation, environment []string) (candidate workspace.OperationResult, err error) {
	if l.Guardian.live.Load() {
		return candidate, ErrLiveGuardian
	}
	err = l.Scope.RunWork(func(scope execution.PreflightScope) error {
		var actionErr error
		candidate, actionErr = workspaceworker.RunAction(scope, l.Store, operation, environment)
		return actionErr
	})
	return candidate, err
}

func (l Repository) ObserveBaseline(request taskspec.TaskRecord, environment []string) error {
	if l.Guardian.live.Load() {
		return ErrLiveGuardian
	}
	return l.Scope.RunWork(func(scope execution.PreflightScope) error {
		return workspaceworker.ObserveTurnBaseline(scope, l.Store, request, environment)
	})
}

func (l Repository) Action(t *testing.T, store *taskdir.Store, resource *workspaceresource.Resource, kind string) error {
	t.Helper()
	id, err := randomid.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	digest := taskdigest.ComputeSHA256([]byte("action " + id))
	request := workspace.OperationRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, OperationID: id, WorkspaceID: resource.Request().WorkspaceID,
		Kind: kind, Subject: Subject(kind), Deadline: time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano),
		WorkerExecutable: "/fixture/delegate-run", WorkerSHA256: digest,
		Supervisor: supervisorfixturegeneration.ContinuationSupervisorRef(store.Root, digest, "unix:/fixture/pueue.sock"),
	}
	if kind == workspace.OperationForget {
		intent, intentErr := resource.ForgetIntent(l.Scope.Context)
		if intentErr != nil {
			return intentErr
		}
		request.Subject, err = workspacebinding.ForgetSubject(intent)
		if err != nil {
			return err
		}
		request.Deadline = intent.Deadline
	}
	operation, err := workspaceoperation.OpenOperation(l.Scope.Context, store, request)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if kind == workspace.OperationForget {
		intent, intentErr := resource.ForgetIntent(l.Scope.Context)
		if intentErr != nil {
			return intentErr
		}
		if _, err = resource.AssociateOperation(l.Scope.Context, workspacebinding.ForgetPurpose(intent), request); err != nil {
			return err
		}
	}
	actor := l
	actor.Store = store
	_, err = actor.RunOperation(operation, os.Environ())
	return err
}
