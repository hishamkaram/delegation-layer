package queuecaller_test

import (
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/descriptorprobe"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/queuecaller"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/queueremoval"
	pueueenv "github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"
	queueprocess "github.com/hishamkaram/delegation-layer/internal/supervisor/queuemaintenance/process"
	testpaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestQueueMaintenanceOwnerSurvivesInitiatingProcessExit(t *testing.T) {
	fixture := queueremoval.Block(t)
	queuecaller.Exit(t, fixture.Root())
	fixture.WaitBlocked(t)
	fixture.AssertStillBlocked(t)
	fixture.Release(t)
	fixture.AssertCompleted(t)
}

func TestQueueMaintenanceLaunchParent(t *testing.T) { queuecaller.Launch(t) }

func TestQueueMaintenanceOwnerSurvivesCallerProcessGroupInterruption(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("independent Unix sessions require Linux or Darwin")
	}
	fixture := queueremoval.Block(t)
	caller := queuecaller.Start(t, fixture.Root())
	fixture.WaitBlocked(t)
	caller.Interrupt(t)
	fixture.AssertStillBlocked(t)
	fixture.Release(t)
	fixture.AssertCompleted(t)
}

func TestQueueMaintenanceOwnerDoesNotInheritUnrelatedDescriptor(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("descriptor inheritance test requires Unix fcntl semantics")
	}
	root := testpaths.CanonicalTempDir(t)
	descriptor := descriptorprobe.Mark(t, root)
	executable := launch.Executable(t)
	done, err := queueprocess.StartQueueMaintenanceOwnerWithEnvironment(t.Context(), executable, root, pueueenv.Default())
	if err != nil {
		t.Fatal(err)
	}
	waitForFailedQueueMaintenanceOwner(t, done)
	descriptorprobe.RequireClosedInChild(t, root, descriptor)
}

func waitForFailedQueueMaintenanceOwner(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case waitErr := <-done:
		if waitErr == nil {
			t.Fatal("maintenance helper without a supervisor binding exited successfully")
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("maintenance helper was not reaped")
	}
}

func TestQueueMaintenanceOwnerIsReapedWhileCallerLives(t *testing.T) {
	executable := launch.Executable(t)
	var err error
	done, err := queueprocess.StartQueueMaintenanceOwnerWithEnvironment(t.Context(), executable, filepath.Join(t.TempDir(), "missing-state"), pueueenv.Default())
	if err != nil {
		t.Fatal(err)
	}
	waitForFailedQueueMaintenanceOwner(t, done)
}
