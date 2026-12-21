package submission_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/generationfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling/submission"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// writeRuntimeRestartRecord records a runtime restart of the published
// generation in the given phase, as the restart owner leaves it.
func writeRuntimeRestartRecord(t *testing.T, root string, binding supervisorref.SupervisorRef, phase string) {
	t.Helper()
	rootID := readRootID(t, root)
	reference := func(sequence int) string {
		return fmt.Sprintf("v1:%s:%d:%032x:%s", rootID, sequence, sequence, strings.Repeat("a", 64))
	}
	record := map[string]any{"schema_version": task.SchemaVersion, "runtime_restart": map[string]any{
		"from": reference(1), "binding": binding, "phase": phase,
		"old_pid": 101, "old_process_start": "recorded-old", "successor": reference(2),
		"new_pid": 102, "new_process_start": "recorded-new",
	}}
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, ".supervisor", "bootstrap.pending"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func readRootID(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	var identity rootrecord.RootRecord
	if err = controlrecord.DecodeStrict(data, &identity); err != nil {
		t.Fatal(err)
	}
	return identity.RootID
}

// The production gate admits work over a ready runtime restart only after the
// restart record it read is proven durable: a crash before that barrier
// returns the restart to its accepted handoff, which then waits for a
// quiescence the admitted work prevents. A restart still at its handoff is
// refused without a barrier.
func TestProductionSubmissionGateProvesAReadyRuntimeRestart(t *testing.T) {
	f := newProvenGateFixture(t)
	root := f.owner.Store.Root
	published, found, err := bindingrecord.Read(root)
	if err != nil || !found {
		t.Fatalf("published generation = %t, %v", found, err)
	}
	gate := submission.SubmissionGate(root)
	runtime := f.client.RuntimeBinding()

	writeRuntimeRestartRecord(t, root, published, "successor_accepted")
	restore := generationfixture.FailPrivateSupervisorBarrier(t, f.base)
	_, err = gate(t.Context(), runtime)
	refused := errors.Is(err, restartstate.ErrPrivateRuntimeRestartPending) || errors.Is(err, pueue.ErrPrivateSupervisorSubmissionIncomplete)
	if !refused || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("gate over a pending handoff = %v, want a refusal without a barrier", err)
	}
	writeRuntimeRestartRecord(t, root, published, "ready")
	if complete, completeErr := generationhistory.Complete(root, published); completeErr != nil || !complete {
		t.Fatalf("report of the ready generation = %t, %v; a report needs no barrier", complete, completeErr)
	}
	authorization, err := gate(t.Context(), runtime)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || authorization != (pueue.SubmissionAuthorization{}) {
		t.Fatalf("gate over an unproven ready restart = %+v, %v; want uncertain durability and no authorization", authorization, err)
	}
	restore()
	if _, err = gate(t.Context(), runtime); err != nil {
		t.Fatalf("gate after the ready restart is proven = %v", err)
	}
}
