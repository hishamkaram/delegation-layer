package turnbaseline

import (
	"errors"
	"os/exec"
	"testing"
	"time"

	lineagefixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/lineage"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// A lineage query while the guardian owns the test process is refused before
// any command or native scope starts, through every lineage launch path. The
// task's own launch then completes normally, the guardian joins its finite
// worker's ordinary exit, and lineage queries work again once it has joined.
func NativeBaselineGuardianRefusesIndependentLineageQuery(t *testing.T, launch Launch) {
	fixture := newNativeBaselineTask(t, launch)
	owner := fixture.guardian(t, time.Minute)
	direct := exec.Command("git", "-C", fixture.lineage.Main, "rev-parse", "HEAD")
	if err := fixture.lineage.Launch(direct); !errors.Is(err, lineagefixture.ErrLiveGuardian) || direct.Process != nil {
		t.Fatalf("live-owner launch boundary: process=%v err=%v", direct.Process, err)
	}
	viaRunner := exec.Command("git", "-C", fixture.lineage.Main, "rev-parse", "HEAD")
	if err := fixture.lineage.Git.Runner.Run(fixture.lineage.Scope.Context, viaRunner); !errors.Is(err, lineagefixture.ErrLiveGuardian) || viaRunner.Process != nil {
		t.Fatalf("live-owner workspace Git runner: process=%v err=%v", viaRunner.Process, err)
	}
	if succeeded, err := fixture.lineage.GitExitsZero(fixture.lineage.Main, "rev-parse", "HEAD"); !errors.Is(err, lineagefixture.ErrLiveGuardian) || succeeded {
		t.Fatalf("live-owner exit query became an ordinary result: succeeded=%v err=%v", succeeded, err)
	}
	result := fixture.run(owner.child, fixture.dependencies())
	if result.Code != 0 || result.Err != nil || result.Response.Publication != task.PublicationCommitted.String() || fixture.starts.Load() != 1 {
		t.Fatalf("managed launch after refused queries: code=%d err=%v starts=%d response=%+v", result.Code, result.Err, fixture.starts.Load(), result.Response)
	}
	if err := owner.finish(t); err != nil {
		t.Fatalf("guardian after refused queries: %v", err)
	}
	assertBaselineWorkerExited(t, fixture.td)
	if head := fixture.lineage.GitIn(t, fixture.registration.CheckoutPath, "rev-parse", "HEAD"); head != fixture.registration.BaseOID {
		t.Fatalf("lineage query after the guardian joined: HEAD %q, want %s", head, fixture.registration.BaseOID)
	}
}
