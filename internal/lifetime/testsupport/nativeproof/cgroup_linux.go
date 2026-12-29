package nativeproof

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	lifetimesession "github.com/hishamkaram/delegation-layer/internal/lifetime/session"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/pidfixture"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/proofreceipt"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

const (
	linuxCgroupDescendantHelperMode = "DELEGATE_LINUX_CGROUP_DESCENDANT_HELPER"
	linuxCgroupDescendantPIDFile    = "DELEGATE_LINUX_CGROUP_DESCENDANT_PID_FILE"
	linuxCgroupDescendantWorkDir    = "DELEGATE_LINUX_CGROUP_DESCENDANT_WORK_DIR"
)

func ProveCgroup(t *testing.T) {
	plan, err := lifetime.Prepare("native-root", "task", "setsid-descendant")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Kind() != lifetimebackend.KindCgroupV2 {
		t.Skipf("cgroup v2 delegation unavailable; selected %s", plan.Kind())
	}
	exerciseLinuxNativeCgroupContainment(t, plan, nil)
}

func RunDescendant(t *testing.T) {
	if os.Getenv(linuxCgroupDescendantHelperMode) != "1" {
		return
	}
	pidFile := os.Getenv(linuxCgroupDescendantPIDFile)
	workDir := os.Getenv(linuxCgroupDescendantWorkDir)
	if pidFile == "" || workDir == "" {
		t.Fatal("cgroup descendant helper inputs are missing")
	}
	child := exec.Command("sleep", "5")
	child.Dir = workDir
	if err := lifetimesession.ConfigureIndependentSession(child); err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	// A failed PID receipt cannot transfer responsibility for this finite
	// child. Consume its Wait in either case, including publication failure.
	publishErr := pidfixture.Publish(pidFile, child.Process.Pid)
	waitErr := child.Wait()
	if err := errors.Join(publishErr, waitErr); err != nil {
		t.Fatal(err)
	}
}

func exerciseLinuxNativeCgroupContainment(t *testing.T, plan lifetimeplan.Plan, receipt *proofreceipt.Receipt) proofreceipt.Observation {
	t.Helper()
	fixture := startNativeCgroupCommand(t, plan, receipt)
	scope := fixture.scope
	cmd := fixture.cmd
	childPIDPath := fixture.childPIDPath
	launchRef, err := scope.ObserveStarted(cmd.Process.Pid)
	if err != nil {
		t.Fatalf("observe cgroup launch: %v", err)
	}
	fixture.launchRef = launchRef
	fixture.launchObserved = true
	childPID := pidfixture.Wait(t, childPIDPath)
	childRef, err := processwatch.ObserveStartedProcess(childPID)
	if err != nil {
		t.Fatalf("observe setsid descendant PID %d: %v", childPID, err)
	}
	childPresent, err := processwatch.ProcessPresent(childRef)
	if err != nil || !childPresent {
		t.Fatalf("setsid descendant before termination = present %t, err %v", childPresent, err)
	}
	if destroyErr := scope.DestroyEmpty(); !errors.Is(destroyErr, scopeerr.ErrNotEmpty) {
		t.Fatalf("DestroyEmpty on populated cgroup = %v, want ErrNotEmpty", destroyErr)
	}
	ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancel()
	if terminateErr := scope.Terminate(ctx, []launchidentity.LaunchRef{launchRef}); terminateErr != nil {
		t.Fatalf("Terminate: %v", terminateErr)
	}
	waitErr := cmd.Wait()
	fixture.waited = true
	if waitErr == nil {
		t.Fatal("terminated cgroup command returned nil Wait error")
	}
	empty, err := scope.Empty([]launchidentity.LaunchRef{launchRef})
	if err != nil {
		t.Fatal(err)
	}
	if !empty {
		t.Fatal("cgroup remained populated after cgroup.kill")
	}
	childPresent, err = processwatch.ProcessPresent(childRef)
	if err != nil {
		t.Fatal(err)
	}
	if childPresent {
		t.Fatalf("setsid descendant PID %d survived cgroup termination", childPID)
	}
	if err := scope.DestroyEmpty(); err != nil {
		proofreceipt.DestroyFailure(receipt, scope)
		t.Fatalf("DestroyEmpty after cgroup.kill: %v", err)
	}
	fixture.destroyed = true
	if err := scope.Release(); err != nil {
		proofreceipt.ReleaseFailure(receipt, scope)
		t.Fatalf("Release after cgroup.kill: %v", err)
	}
	fixture.released = true
	proofreceipt.Released(receipt)
	if err := scope.DestroyEmpty(); err != nil {
		t.Fatalf("repeated DestroyEmpty after cgroup.kill: %v", err)
	}
	return proofreceipt.Observation{
		Primitive:       "cgroup-v2 cgroup.kill with setsid descendant",
		Observed:        "setsid descendant terminated; command Wait consumed once; scope empty and destroyed",
		ScopeIdentifier: scope.Reference().Identifier(),
	}
}

type nativeCgroupFixture struct {
	scope          *lifetime.Scope
	cmd            *exec.Cmd
	childPIDPath   string
	launchRef      launchidentity.LaunchRef
	launchObserved bool
	waited         bool
	destroyed      bool
	released       bool
	receipt        *proofreceipt.Receipt
}

func startNativeCgroupCommand(t *testing.T, plan lifetimeplan.Plan, receipt *proofreceipt.Receipt) *nativeCgroupFixture {
	t.Helper()
	childPIDPath := filepath.Join(t.TempDir(), "setsid-descendant.pid")
	cmd := descendantCommand(t, childPIDPath, "^TestLinuxNativeCgroupDescendantHelper$")
	scope, err := lifetime.CreatePrepared(plan)
	if err != nil {
		t.Fatal(err)
	}
	fixture := &nativeCgroupFixture{scope: scope, cmd: cmd, childPIDPath: childPIDPath, receipt: receipt}
	t.Cleanup(func() { cleanupNativeCgroupFixture(t, fixture) })
	if configureErr := scope.Configure(cmd); configureErr != nil {
		t.Fatal(configureErr)
	}
	if startErr := cmd.Start(); startErr != nil {
		t.Fatal(startErr)
	}
	return fixture
}

func descendantCommand(t *testing.T, path, target string) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(executable, "-test.run", target)
	cmd.Dir = filepath.Dir(path)
	cmd.Env = append(os.Environ(),
		linuxCgroupDescendantHelperMode+"=1",
		linuxCgroupDescendantPIDFile+"="+path,
		linuxCgroupDescendantWorkDir+"="+cmd.Dir,
	)
	return cmd
}

func cleanupNativeCgroupFixture(t *testing.T, fixture *nativeCgroupFixture) {
	t.Helper()
	if fixture.cmd.Process != nil && !fixture.waited {
		ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
		refs := []launchidentity.LaunchRef(nil)
		if fixture.launchObserved {
			refs = []launchidentity.LaunchRef{fixture.launchRef}
		}
		if err := fixture.scope.Terminate(ctx, refs); err != nil {
			t.Errorf("cleanup cgroup Terminate: %v", err)
		}
		cancel()
		if err := fixture.cmd.Wait(); err != nil {
			t.Logf("cleanup cgroup command exited with: %v", err)
		}
		fixture.waited = true
	}
	if !fixture.destroyed {
		if err := fixture.scope.DestroyEmpty(); err != nil {
			if fixture.receipt != nil {
				proofreceipt.DestroyFailure(fixture.receipt, fixture.scope)
			}
			t.Errorf("cleanup cgroup DestroyEmpty: %v", err)
			return
		}
		fixture.destroyed = true
	}
	if !fixture.released {
		if err := fixture.scope.Release(); err != nil {
			if fixture.receipt != nil {
				proofreceipt.ReleaseFailure(fixture.receipt, fixture.scope)
			}
			t.Errorf("cleanup cgroup Release: %v", err)
			return
		}
		fixture.released = true
		proofreceipt.Released(fixture.receipt)
	}
}
