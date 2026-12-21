package recordedoutput

import (
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordedcase"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Turn struct {
	Case               recordedcase.Case
	Session, Workspace string
}

func (f Turn) Seal(t *testing.T, td *taskdir.TaskDir, reference predicateref.PredicateRef) {
	t.Helper()
	start, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	arguments := slices.Repeat([]string{"argument"}, 32)
	for _, output := range meta.OutputArtifacts {
		arguments[output.ArgumentIndex] = ""
	}
	if _, err = td.PrepareLaunchFiles(arguments); err != nil {
		t.Fatalf("prepare launch files: %v", err)
	}
	if err = td.RecordProviderIdentity(tasksession.SessionIdentity{Provider: f.Case.Provider, ConversationID: f.Session}); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordStarted(0); err != nil {
		t.Fatal(err)
	}
	if err = td.WriteRawFiles(strings.Join(f.Case.Stream(f.Session, f.Workspace), "\n"), ""); err != nil {
		t.Fatal(err)
	}
	if err = td.ImportOutputArtifacts(); err != nil {
		t.Fatalf("import output artifacts: %v", err)
	}
	if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", reference); err != nil {
		t.Fatalf("seal: %v", err)
	}
	if err = start.Release(); err != nil {
		t.Fatal(err)
	}
	requireCommitted(t, td, reference)
}

// requireCommitted checks that the sealed turn publishes the expected answer.
func requireCommitted(t *testing.T, td *taskdir.TaskDir, reference predicateref.PredicateRef) {
	t.Helper()
	outcome, cleanupErr, collectErr := td.Collect(reference)
	if cleanupErr != nil || collectErr != nil || outcome == nil || outcome.Verdict != task.VerdictCommitted {
		t.Fatalf("sealing predecessor cleanup=%v collect=%v outcome=%+v", cleanupErr, collectErr, outcome)
	}
}
