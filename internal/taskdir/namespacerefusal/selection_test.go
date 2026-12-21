package namespacerefusal_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/connectorfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

func TestConnectorPartialFenceRechecksCompletedPreparation(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	connectorfixture.Enable(t, store)
	req, meta, brief := taskfixture.Input(t, store.RootID)
	directory := filepath.Join(store.Root, "tasks", req.TaskID)
	initial, err := store.CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	testassert.Must(t, initial.Close())
	testassert.Must(t, os.Remove(filepath.Join(directory, "meta.json")))
	// The caller's selection predates completion. The owner must not treat that
	// earlier partial observation as permission to refuse a now-complete task.
	frozen, err := store.RecordedTaskIdentityContext(t.Context(), req.TaskID)
	testassert.Must(t, err)
	if _, err = os.Stat(filepath.Join(directory, "meta.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fixture was not partial: %v", err)
	}
	created, err := store.CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, created.Close()) })
	for _, selection := range []struct {
		name     string
		request  *taskdir.RecordedTaskIdentity
		operator bool
	}{{"frozen", frozen, false}, {"operator", nil, true}} {
		t.Run(selection.name, func(t *testing.T) {
			result, fenceErr := store.FencePartialTaskContext(t.Context(), req.TaskID, taskdir.PartialFenceSelection{Frozen: selection.request, OperatorUnattributed: selection.operator})
			testassert.Must(t, fenceErr)
			if result.Resolution != "existing" {
				t.Fatalf("complete preparation was refused: %+v", result)
			}
			refusal, readErr := store.ReadNamespaceRefusalContext(t.Context(), req.TaskID)
			testassert.Must(t, readErr)
			if refusal != nil {
				t.Fatalf("complete preparation acquired refusal: %+v", refusal)
			}
		})
	}
}

func TestConnectorPartialFenceAppliesSpecToFrozenSelection(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	connectorfixture.Enable(t, store)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	testassert.Must(t, os.Remove(filepath.Join(td.Dir, "meta.json")))
	frozen, err := store.RecordedTaskIdentityContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	result, err := store.FencePartialTaskContext(t.Context(), td.TaskID, taskdir.PartialFenceSelection{Frozen: frozen, ExpectedSpecSHA256: strings.Repeat("f", 64)})
	if !errors.Is(err, task.ErrRequestConflict) || result.Resolution != "unresolved" {
		t.Fatalf("frozen selection ignored supplied spec: %+v %v", result, err)
	}
	refusal, err := store.ReadNamespaceRefusalContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if refusal != nil {
		t.Fatal("mismatching frozen selection committed refusal")
	}
}

func TestConnectorPartialFenceRequiresAbsentEntrySpecEvidence(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	connectorfixture.Enable(t, store)
	before := testfiles.Snapshot(t, store.Root)
	result, err := store.FencePartialTaskContext(t.Context(), strings.Repeat("a", 32), taskdir.PartialFenceSelection{OperatorUnattributed: true, ExpectedSpecSHA256: strings.Repeat("f", 64)})
	if !errors.Is(err, task.ErrEvidenceFault) || result.Resolution != "unresolved" {
		t.Fatalf("absent task entry yielded spec proof: %+v %v", result, err)
	}
	if !reflect.DeepEqual(before, testfiles.Snapshot(t, store.Root)) {
		t.Fatal("absent guarded entry caused filesystem mutation")
	}
}

func TestConnectorPartialFenceHashesActualRequestBytes(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	connectorfixture.Enable(t, store)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	testassert.Must(t, os.Remove(filepath.Join(td.Dir, "meta.json")))
	path := filepath.Join(td.Dir, "task.json")
	original, err := os.ReadFile(path)
	testassert.Must(t, err)
	var formatted bytes.Buffer
	testassert.Must(t, json.Indent(&formatted, original, "", "  "))
	actual := append(formatted.Bytes(), '\n')
	if bytes.Equal(original, actual) {
		t.Fatal("fixture did not change request representation")
	}
	testassert.Must(t, os.WriteFile(path, actual, 0o600))
	result, err := store.FencePartialTaskContext(t.Context(), td.TaskID, taskdir.PartialFenceSelection{OperatorUnattributed: true, ExpectedSpecSHA256: taskdigest.ComputeSHA256(actual)})
	testassert.Must(t, err)
	if result.Resolution != "permanently_refused" || result.Refusal == nil || !result.Refusal.Unattributed {
		t.Fatalf("exact request bytes failed operator spec proof: %+v", result)
	}
}
