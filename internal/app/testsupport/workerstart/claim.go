package workerstart

import (
	"os"
	"testing"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
)

func RequireUnclaimed(t *testing.T, store *taskdir.Store, taskID string) {
	t.Helper()
	control, err := store.OpenInspection(taskID, false)
	if err != nil {
		t.Fatal(err)
	}
	var start inspectioncontract.StartRecord
	readErr := controlfixture.Read(control, "start.json", &start)
	if closeErr := control.Close(); closeErr != nil {
		t.Error(closeErr)
	}
	causeassert.Require(t, "non-managed worker start marker", readErr, os.ErrNotExist)
}
