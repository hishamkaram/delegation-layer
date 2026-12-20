package result_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logrange"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func TestWorkbenchPublishedResultReadDoesNotPublishPendingSeal(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, true)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	w := app.NewWorkbench(app.Dependencies{PredicateRegistry: nativecatalog.Predicates})
	if _, err := w.ReadPublishedResult(t.Context(), app.Arguments{Values: commandinput.Values{Root: store.Root, TaskID: req.TaskID}}, 64); err == nil {
		t.Fatal("sealed pending task was presented as published")
	}
	if _, err := os.Lstat(filepath.Join(td.Dir, "outcome.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("passive result read published or changed outcome: %v", err)
	}
	if _, cleanupErr, err := td.Collect(predicateref.FixturePredicateRef()); err != nil || cleanupErr != nil {
		t.Fatalf("fixture collect: %v/%v", err, cleanupErr)
	}
	result, err := w.ReadPublishedResult(t.Context(), app.Arguments{Values: commandinput.Values{Root: store.Root, TaskID: req.TaskID}}, 1)
	if err != nil || len(result.Data) != 1 || result.TotalBytes < 1 {
		t.Fatalf("committed result = %+v, %v", result, err)
	}
	if _, err := w.ReadLogRange(t.Context(), app.Arguments{Values: commandinput.Values{Root: store.Root, TaskID: req.TaskID, LogOptions: commandinput.LogOptions{LogStream: "stdout", LogLimit: logrange.MaxBytes}}}); err != nil {
		t.Fatalf("local log range: %v", err)
	}
}
