package schedulerhost

import (
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// A stop that finds no host names the next step, since repeating it cannot help.
func TestAStopWithoutAHostSaysWhatToDo(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	store, err := taskdir.InitializeConnectorStoreContext(t.Context(), root, predicate.Default(), false)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	response, code, err := Control(t.Context(), commandinput.Values{Root: root, SchedulerAction: "stop"}, predicate.Default)
	if err != nil || code != 3 || response.Scheduler == nil || response.Scheduler.State != "no_host_observed" || response.Scheduler.NextAction != "inspect_scheduler" {
		t.Fatalf("exit %d, %+v, %v", code, response.Scheduler, err)
	}
}
