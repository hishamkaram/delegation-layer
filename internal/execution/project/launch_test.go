package project_test

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/projectfixture"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
)

func connectorPathCwdBind(t *testing.T, store *taskdir.Store, request *taskspec.TaskRecord) {
	t.Helper()
	runfixture.Require(t, store.EnableWorkspaceConnectorContext(t.Context(), true, true))
	root, err := store.RootTokenContext(t.Context())
	runfixture.Require(t, err)
	project, err := projectdir.ObservePath(t.Context(), request.CanonicalCwd)
	runfixture.Require(t, err)
	request.ConnectorContext = &taskconnector.ConnectorContext{RootToken: root, Project: project}
}

func TestPathConnectorExecutionSelectsReplacementBeforeChildAcquisition(t *testing.T) {
	for _, phase := range []string{"preflight", "native_start"} {
		t.Run(phase, func(t *testing.T) {
			directory, permit, plan, evidence := connectorCwdTaskBinding(t, true, true)
			original, err := connectorCwdStat(plan.Directory)
			runfixture.Require(t, err)
			swap := &connectorCwdReplacement{phase: phase, path: plan.Directory}
			result := execution.Run(directory, permit, plan, execution.Options{
				Lifetime:  &projectfixture.Gate{Runner: plan.Executable},
				Preflight: swap.preflight,
				Hooks:     execution.Hooks{Start: swap.start, Wait: swap.wait},
			})
			runfixture.Require(t, swap.err)
			runfixture.AssertSuccess(t, result)
			if swap.starts.Load() != 1 || swap.waits.Load() != 1 {
				t.Fatalf("path provider Start/Wait = %d/%d, want 1/1", swap.starts.Load(), swap.waits.Load())
			}
			visible, err := connectorCwdStat(plan.Directory)
			runfixture.Require(t, err)
			data, err := os.ReadFile(evidence)
			runfixture.Require(t, err)
			var observed connectorCwdIdentity
			runfixture.Require(t, json.Unmarshal(data, &observed))
			if visible == original || observed != visible {
				t.Fatalf("path child did not select current replacement: original=%+v visible=%+v child=%+v", original, visible, observed)
			}
		})
	}
}

// The provider reports its initial cwd, then blocks on an invocation-owned pipe.
// Capture replaces that pathname before releasing it, proving the replacement
// happens while the actual fixture process is alive rather than after Wait.
func TestPathConnectorRunningCwdHelper(t *testing.T) {
	evidence := os.Getenv("DELEGATE_PATH_CONNECTOR_CWD_EVIDENCE")
	if evidence == "" {
		return
	}
	identity, err := connectorCwdStat(".")
	if err == nil {
		var encoded []byte
		encoded, err = json.Marshal(identity)
		if err == nil {
			_, err = os.Stdout.Write(append(encoded, '\n'))
		}
	}
	if err != nil {
		os.Exit(41)
	}
	release := os.NewFile(3, "path-provider-release")
	var token [1]byte
	_, readErr := io.ReadFull(release, token[:])
	if err = errors.Join(readErr, release.Close()); err != nil || token[0] != 1 {
		os.Exit(42)
	}
	identity, err = connectorCwdStat(".")
	if err == nil {
		var encoded []byte
		encoded, err = json.Marshal(identity)
		if err == nil {
			err = os.WriteFile(evidence, encoded, 0o600)
		}
	}
	if err == nil {
		_, err = io.Copy(os.Stdout, os.Stdin)
	}
	if err != nil {
		os.Exit(43)
	}
	os.Exit(0)
}

type pathConnectorReleaseLifetime struct {
	projectfixture.Gate
	release *os.File
}

func (l *pathConnectorReleaseLifetime) StartProjectCommand(command *exec.Cmd, directory *os.File, launch taskconnector.ProjectLaunchContext, start func() error) error {
	command.ExtraFiles = append(command.ExtraFiles, l.release)
	return l.Gate.StartProjectCommand(command, directory, launch, start)
}

type pathConnectorReplacementObserver struct {
	path    string
	release *os.File
	once    sync.Once
	err     error
}

func (o *pathConnectorReplacementObserver) Observe([]byte) {
	o.once.Do(func() {
		o.err = os.Rename(o.path, o.path+"-moved")
		if o.err == nil {
			o.err = os.Mkdir(o.path, 0o700)
		}
		_, releaseErr := o.release.Write([]byte{1})
		o.err = errors.Join(o.err, releaseErr, o.release.Close())
	})
}

func (o *pathConnectorReplacementObserver) Complete() error { return o.err }

func TestPathConnectorExecutionKeepsRunningCwdAndSealsAfterReplacement(t *testing.T) {
	directory, permit, plan, evidence := connectorCwdTaskBinding(t, true, true)
	original, err := connectorCwdStat(plan.Directory)
	runfixture.Require(t, err)
	reader, writer, err := os.Pipe()
	runfixture.Require(t, err)
	t.Cleanup(func() {
		for _, file := range []*os.File{reader, writer} {
			if closeErr := file.Close(); closeErr != nil && !errors.Is(closeErr, os.ErrClosed) {
				t.Error(closeErr)
			}
		}
	})
	plan.Arguments = []string{"-test.run=^TestPathConnectorRunningCwdHelper$"}
	plan.Environment = append(plan.Environment, "DELEGATE_PATH_CONNECTOR_CWD_EVIDENCE="+evidence)
	lifetime := &pathConnectorReleaseLifetime{Gate: projectfixture.Gate{Runner: plan.Executable}, release: reader}
	observer := &pathConnectorReplacementObserver{path: plan.Directory, release: writer}
	var ownership connectorCwdReplacement
	result := execution.Run(directory, permit, plan, execution.Options{Lifetime: lifetime, Identity: observer, Hooks: execution.Hooks{Start: ownership.start, Wait: ownership.wait}})
	runfixture.Require(t, observer.err)
	runfixture.AssertSuccess(t, result)
	if ownership.starts.Load() != 1 || ownership.waits.Load() != 1 {
		t.Fatalf("running path provider Start/Wait = %d/%d, want 1/1", ownership.starts.Load(), ownership.waits.Load())
	}
	data, err := os.ReadFile(evidence)
	runfixture.Require(t, err)
	var observed connectorCwdIdentity
	runfixture.Require(t, json.Unmarshal(data, &observed))
	visible, err := connectorCwdStat(plan.Directory)
	runfixture.Require(t, err)
	if observed != original || observed == visible {
		t.Fatalf("running cwd changed with path replacement: initial=%+v running=%+v visible=%+v", original, observed, visible)
	}
	sealed, cleanupErr, err := directory.CollectContext(t.Context(), predicateref.FixturePredicateRef())
	runfixture.Require(t, errors.Join(cleanupErr, err))
	if sealed.Verdict != task.VerdictCommitted {
		t.Fatalf("path replacement prevented durable sealing: %+v", sealed)
	}
}
