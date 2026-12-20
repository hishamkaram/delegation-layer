package existingtask_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/existingtask"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/briefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/submissionfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/prooffixture"
)

func TestDispatchExistingMissingPreparedRecordsCannotCreateWhenExistingOnly(t *testing.T) {
	store, td, request := briefixture.New(t)
	// Model loss after the connector's complete-preparation prevalidation.
	if _, _, _, _, err := td.PreparedIdentity(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(td.Dir, "task.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	meta := filepath.Join(td.Dir, "meta.json")
	if err = os.Remove(meta); err != nil {
		t.Fatal(err)
	}
	result := existingtask.DispatchExistingContext(t.Context(), existingtask.ExistingTaskOptions{ExistingOnly: true}, store, td, *request)
	if !errors.Is(result.Failure, os.ErrNotExist) || result.Stage != existingtask.ExistingPreparation || result.Creation != nil || result.Submission != nil || result.Retried || result.TaskCloseError != nil {
		t.Fatalf("existing-only recovery attempted fresh work or lost preparation failure: %+v", result)
	}
	if _, err = os.Stat(meta); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("existing-only recovery repaired missing metadata: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("existing-only recovery changed canonical request: %v", err)
	}
}

func TestDispatchExistingProvesEarlyRefusals(t *testing.T) {
	for _, reason := range []string{"binding", "corruption"} {
		t.Run(reason, func(t *testing.T) { checkExistingRefusal(t, reason) })
	}
}

func checkExistingRefusal(t *testing.T, reason string) {
	t.Helper()
	store, td, request := briefixture.New(t)
	options := existingtask.ExistingTaskOptions{ExistingOnly: true}
	var want error = task.ErrRequestConflict
	if reason == "binding" {
		options.Selection.ConfigPath = filepath.Join(t.TempDir(), "other")
	} else {
		want = controlrecord.ErrDuplicateKey
		if err := os.WriteFile(filepath.Join(td.Dir, "submit.json"), []byte(`{"a":1,"a":2}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dispatch := func() error {
		handle, err := store.OpenTask(td.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		result := existingtask.DispatchExistingContext(t.Context(), options, store, handle, *request)
		requirePreparationRefusal(t, result)
		return result.Failure
	}
	store.SetFaultInjector(prooffixture.FailDirectory(td.Dir))
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if err := dispatch(); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, want) {
		t.Errorf("unproven refusal = %v", err)
	}
	store.SetFaultInjector(nil)
	if err := dispatch(); !errors.Is(err, want) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("proven refusal = %v, want %v", err, want)
	}
}

func requirePreparationRefusal(t *testing.T, result existingtask.ExistingTaskResult) {
	t.Helper()
	if result.Stage != existingtask.ExistingPreparation || result.Inspection != nil || result.RootID != "" || result.TaskID != "" ||
		result.Creation != nil || result.Submission != nil || result.Retried || result.TaskCloseError != nil {
		t.Fatalf("expected preparation refusal: %+v", result)
	}
}

func TestDispatchExistingDefaultKeepsIncompletePreparationFallback(t *testing.T) {
	store, td, request := briefixture.New(t)
	if err := os.Remove(filepath.Join(td.Dir, "meta.json")); err != nil {
		t.Fatal(err)
	}
	result := existingtask.DispatchExistingContext(t.Context(), existingtask.ExistingTaskOptions{}, store, td, *request)
	// Empty creation dependencies stop before admission; the creation observation
	// proves ordinary callers still enter their established fallback owner.
	if result.Creation == nil || result.Submission != nil || result.Retried || result.TaskCloseError != nil {
		t.Fatalf("ordinary recovery lost its incomplete-preparation fallback: %+v", result)
	}
}

// An existing dispatch repairs and reconciles the queue on a submission only
// when the proof of the task directory covers it. A submission linked after
// the records were read is not acted on by this pass: the task is handled as
// unsubmitted, here stopping at the explicit-runner check of that branch.
func TestDispatchExistingActsOnlyOnASubmissionItsProofCovers(t *testing.T) {
	store, td, request := briefixture.New(t)
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	publisher, err := store.OpenTask(td.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	permit, err := publisher.PrepareSubmission(meta.SupervisorConfig)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(td.Dir, "submit.json")
	record, err := os.ReadFile(path)
	if err = errors.Join(err, permit.Release(), publisher.Close()); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}

	late := submissionfixture.DuringProof(td.Dir, record)
	store.SetFaultInjector(late)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	options := existingtask.ExistingTaskOptions{Selection: supervisorconfiguration.AdmissionSelection{Runner: "/another/runner"}}
	result := existingtask.DispatchExistingContext(t.Context(), options, store, td, *request)
	if !late.Linked() || late.Err() != nil {
		t.Fatalf("the late submission was not linked during the proof: linked=%t err=%v", late.Linked(), late.Err())
	}
	if result.Stage != existingtask.ExistingExplicitRunner || !errors.Is(result.Failure, taskfault.ErrIdentityMismatch) || result.Submission != nil {
		t.Fatalf("dispatch acted on a submission its proof did not cover: %+v", result)
	}
}
