package inputs_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	remoteinputs "github.com/hishamkaram/delegation-layer/internal/remote/payload/inputs"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/inputs/binding"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// A commit reads readiness after the stage's proof; a readiness of another
// workspace is refused only once that read is proven.
func TestStageCommitMismatchIsReportedOnlyOnceItsReadIsProven(t *testing.T) {
	ctx := transferbudget.Context(t)
	destination, commit, identity := committedStageReplay(t)
	journalDir := filepath.Join(destination.Root, "remote-inputs", commit.TaskID)
	journal, err := destination.OpenRemoteInputJournalContext(ctx, commit.TaskID, false)
	if err != nil {
		t.Fatal(err)
	}
	var ready binding.Ready
	err = journal.ReadWithLock(ctx, taskdir.ObserveControlReads, func(tx *taskdir.ControlTransaction) error {
		return tx.Read("ready.json", &ready)
	})
	if err == nil {
		err = os.Remove(filepath.Join(journalDir, "ready.json"))
	}
	if err == nil {
		ready.Cwd += "-elsewhere"
		_, err = journal.PutContext(ctx, "ready.json", ready)
	}
	if err = errors.Join(err, journal.Close()); err != nil {
		t.Fatal(err)
	}
	prooffixture.AssertLastReadMismatch(t, destination, journalDir, func() error {
		response, stageErr := remoteinputs.Stage(ctx, destination, commit, identity)
		if stageErr != nil && response.Transfer != nil {
			t.Errorf("commit returned receipt %+v beside its refusal %v", response.Transfer, stageErr)
		}
		return stageErr
	})
}
