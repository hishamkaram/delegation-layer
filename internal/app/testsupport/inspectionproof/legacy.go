package inspectionproof

import (
	"maps"
	"os"
	"path/filepath"
	"testing"

	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Legacy struct {
	TaskOwnership    string
	BindingOwnership string
	NonLegacyWorker  bool
	MissingProof     bool
	FailedProof      bool
}

func PrepareLegacy(t *testing.T, test Legacy) (*Fixture, *taskdir.TaskDir) {
	t.Helper()
	store, request, workspace, base := newRequest(t)
	fixture := &Fixture{Store: store, Request: request}
	workerPath := filepath.Join(store.Root, ".supervisor", "delegate-run")
	if test.NonLegacyWorker {
		workerPath = filepath.Join(base, "custom-worker")
	}
	if err := os.MkdirAll(filepath.Dir(workerPath), 0o700); err != nil {
		t.Fatal(err)
	}
	workerPath, workerSHA, definition, definitionSHA := newDefinition(t, fixture, base, workspace, workerPath)
	fixture.workerPath = workerPath
	configure(t, fixture, request, workspace, base, test.BindingOwnership, workerSHA, definition, definitionSHA)
	if !test.MissingProof {
		recordResults(t, fixture, !test.FailedProof)
		if test.FailedProof {
			if err := fixture.operation.RecordWorkerExitContext(t.Context(), 7, false); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !test.MissingProof && !test.FailedProof {
		if _, err := fixture.operation.ReadProofContext(t.Context()); err != nil {
			t.Fatalf("fixture lacks successful immutable inspection proof: %v", err)
		}
	}
	fixture.Meta.RunnerExecutable = filepath.Join(store.Root, ".supervisor", "delegate-run")
	if test.NonLegacyWorker {
		execfixture.WriteExecutable(t, fixture.Meta.RunnerExecutable, "old managed task runner")
	}
	fixture.Meta.RunnerOwnership = test.TaskOwnership
	td, err := store.CreateTask(request.TaskID, &request, []byte("inspection brief"), &fixture.Meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := td.Close(); err != nil {
			t.Error(err)
		}
	})
	return fixture, td
}

func LegacyRecords(t *testing.T, fixture *Fixture, td *taskdir.TaskDir) map[string]string {
	t.Helper()
	paths := []string{filepath.Join(td.Dir, "task.json"), filepath.Join(td.Dir, "meta.json")}
	inspectionDir := filepath.Join(fixture.Store.Root, "inspections", fixture.Request.TaskID)
	entries, err := os.ReadDir(inspectionDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) == ".json" {
			paths = append(paths, filepath.Join(inspectionDir, entry.Name()))
		}
	}
	records := make(map[string]string, len(paths))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		records[path] = string(data)
	}
	return records
}

func RequireLegacyRecords(t *testing.T, fixture *Fixture, td *taskdir.TaskDir, before map[string]string) {
	t.Helper()
	if after := LegacyRecords(t, fixture, td); !maps.Equal(before, after) {
		t.Fatal("retry changed immutable task, metadata or inspection records")
	}
}
