package project_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/projectfixture"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/stopfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/tracefixture"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestSupervisedProjectRefusesRetargetBeforeNativeStart(t *testing.T) {
	custody, path, _ := projectfixture.Path(t)
	lifetime := &projectfixture.Gate{}
	starts := 0
	workErr, stopErr := execution.RunSupervised(time.Now().Add(time.Minute), execution.SupervisedOptions{Project: custody, Lifetime: lifetime, Stopper: stopfixture.NoExpiry(t)}, func(scope execution.PreflightScope) error {
		runfixture.Require(t, os.Rename(path, path+"-saved"))
		runfixture.Require(t, os.Symlink(t.TempDir(), path))
		cmd := &exec.Cmd{Dir: path}
		return scope.StartCommand(cmd, func() error { starts++; return nil })
	})
	if workErr == nil || stopErr != nil || starts != 0 || lifetime.ProjectStarts() != 0 || lifetime.OrdinaryStarts() != 0 {
		t.Fatalf("retargeted scope reached native Start: starts=%d work=%v stop=%v", starts, workErr, stopErr)
	}
}

func TestSupervisedProjectRunsReplacementThroughRealChildGate(t *testing.T) {
	custody, path, _ := projectfixture.Path(t)
	executable, err := os.Executable()
	runfixture.Require(t, err)
	executable, err = filepath.EvalSymlinks(executable)
	runfixture.Require(t, err)
	evidence := filepath.Join(t.TempDir(), "cwd.json")
	lifetime := &projectfixture.Gate{Runner: executable}
	workErr, stopErr := execution.RunSupervised(time.Now().Add(time.Minute), execution.SupervisedOptions{Project: custody, Lifetime: lifetime, Stopper: stopfixture.NoExpiry(t)}, func(scope execution.PreflightScope) error {
		runfixture.Require(t, os.Rename(path, path+"-saved"))
		runfixture.Require(t, os.Mkdir(path, 0o700))
		cmd := exec.Command(executable, "-test.run=^TestConnectorCwdHelper$")
		cmd.Dir, cmd.Env = path, append(os.Environ(), "DELEGATE_CONNECTOR_CWD_EVIDENCE="+evidence)
		if startErr := scope.StartCommand(cmd, cmd.Start); startErr != nil {
			return startErr
		}
		return errors.Join(cmd.Wait(), scope.FinishCommand(cmd))
	})
	if workErr != nil || stopErr != nil || lifetime.ProjectStarts() != 1 || lifetime.OrdinaryStarts() != 0 {
		t.Fatalf("path replacement did not use project lifetime: work=%v stop=%v", workErr, stopErr)
	}
	data, err := os.ReadFile(evidence)
	runfixture.Require(t, err)
	var observed connectorCwdIdentity
	runfixture.Require(t, json.Unmarshal(data, &observed))
	want, err := connectorCwdStat(path)
	runfixture.Require(t, err)
	if observed != want {
		t.Fatalf("actual child cwd=%+v, want current selection %+v", observed, want)
	}
}

func TestSupervisedProjectCannotBypassLifetimeOrCwd(t *testing.T) {
	for _, name := range []string{"missing lifetime", "ordinary lifetime", "wrong cwd"} {
		t.Run(name, func(t *testing.T) {
			custody, path, _ := projectfixture.Path(t)
			var lifetime execution.Lifetime
			switch name {
			case "ordinary lifetime":
				lifetime = lifetimefixture.Recording{Events: &tracefixture.Log{}}
			case "wrong cwd":
				lifetime = &projectfixture.Gate{}
				path = t.TempDir()
			}
			starts := 0
			workErr, stopErr := execution.RunSupervised(time.Now().Add(time.Minute), execution.SupervisedOptions{Project: custody, Lifetime: lifetime, Stopper: stopfixture.NoExpiry(t)}, func(scope execution.PreflightScope) error {
				return scope.StartCommand(&exec.Cmd{Dir: path}, func() error { starts++; return nil })
			})
			if workErr == nil || stopErr != nil || starts != 0 {
				t.Fatalf("guard bypassed: starts=%d work=%v stop=%v", starts, workErr, stopErr)
			}
		})
	}
}

func TestSupervisedProjectChecksRootAfterLifetimeClosure(t *testing.T) {
	custody, _, root := projectfixture.Path(t)
	lifetime := lifetimefixture.Cleanup{Close: func(context.Context) error {
		if err := os.Rename(root, root+"-held"); err != nil {
			return err
		}
		return os.Mkdir(root, 0o700)
	}}
	workErr, stopErr := execution.RunSupervised(time.Now().Add(time.Minute), execution.SupervisedOptions{Project: custody, Lifetime: lifetime, Stopper: stopfixture.NoExpiry(t)}, func(execution.PreflightScope) error {
		return nil
	})
	if !errors.Is(workErr, taskfault.ErrIdentityMismatch) || stopErr != nil {
		t.Errorf("root replacement during closure became successful facts: work=%v stop=%v", workErr, stopErr)
	}
	runfixture.Require(t, os.Remove(root))
	runfixture.Require(t, os.Rename(root+"-held", root))
}
