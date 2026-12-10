package supervisor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/retirementtest"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// A task listed by the maintenance scan and retired before its inspection
// holds no runtime work: it is skipped, never a fault. An unrecorded
// disappearance of a listed task stays a resource fault.
func TestRuntimeCandidatesSkipTaskRetiredAfterListing(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	retired := td.TaskID
	retirementtest.Retire(t, store, td)
	vanishedTD, _ := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("d", 32), false, nil)
	if err := vanishedTD.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(vanishedTD.Dir, filepath.Join(t.TempDir(), "moved")); err != nil {
		t.Fatal(err)
	}
	var binding task.SupervisorRef
	if err := inspectRuntimeCandidates(t.Context(), store, runtimeCandidates{tasks: []string{retired}}, false, binding, nil, observeClosure); err != nil {
		t.Fatalf("retired listed task = %v, want skipped", err)
	}
	err := inspectRuntimeCandidates(t.Context(), store, runtimeCandidates{tasks: []string{vanishedTD.TaskID}}, false, binding, nil, observeClosure)
	var resource *RuntimeMaintenanceError
	if !errors.As(err, &resource) || resource.ID != vanishedTD.TaskID {
		t.Fatalf("unrecorded vanished listed task = %v, want its resource fault", err)
	}
}
