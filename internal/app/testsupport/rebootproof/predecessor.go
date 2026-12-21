package rebootproof

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootjournal"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	tasksessionref "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
)

// RequireClosedPreconditions proves the predecessor really carries the
// reported reboot facts, so a refusal cannot come from a wrong fixture.
func RequireClosedPreconditions(t *testing.T, td *taskdir.TaskDir, req *taskspec.TaskRecord) {
	t.Helper()
	rebootjournal.RequireClosed(t, td)
	RequireUnpublished(t, td)
	released, err := td.RunnerLeaseReleased()
	if err != nil || !released {
		t.Fatalf("runner lease released=%t err=%v, want released", released, err)
	}
	identity, err := td.ReadProviderIdentity()
	if err != nil {
		t.Fatalf("exact provider identity unreadable: %v", err)
	}
	prior, err := tasksessionref.ContinuationPrior(td, req)
	if err != nil || prior.Provider != identity.Provider || prior.ConversationID != identity.ConversationID || prior.PredecessorTaskID != req.TaskID {
		t.Fatalf("continuation prior = %+v err=%v", prior, err)
	}
}

// RequireUnpublished proves the provider never published an
// outcome, seal, or stop request.
func RequireUnpublished(t *testing.T, td *taskdir.TaskDir) {
	t.Helper()
	for _, name := range []string{"outcome.json", "provider.exit", "stop"} {
		if _, err := os.Stat(filepath.Join(td.Dir, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s exists or is unreadable: %v", name, err)
		}
	}
	stops, err := td.ReadStopRecords()
	if err != nil || len(stops) != 0 {
		t.Fatalf("stop records = %+v err=%v, want none", stops, err)
	}
	inspection, err := td.Inspect()
	if err != nil || inspection.Outcome != nil {
		t.Fatalf("inspection outcome = %+v err=%v, want none", inspection.Outcome, err)
	}
}
