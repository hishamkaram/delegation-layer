package coldupgrade

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativepair"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradedriver"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// This exercises compiled public commands, the real resident/Wait registry,
// preparation observation/guard and canonical maintenance authorizer. Only its
// scratch installation/root are owned; no provider task or fixture policy runs.
func TestSupervisorUpgradeColdPredecessorPublicCLINative(t *testing.T) {
	clientPath, daemonPath := nativepair.Require(t)
	f := nativecli.New(t, clientPath, daemonPath, filepath.Join("..", "..", "..", ".."))
	f.Build(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	f.EnsureOwner(t, ctx)
	t.Cleanup(func() { f.CloseQuietDrain(t) })
	originalOwner := f.Preflight(t, ctx)
	binding := f.Binding(t)
	original := f.StopOriginal(t, ctx)

	prepared := upgradedriver.Step(t, ctx, f.Root(), f.RootID(), f.Command, "", infraupgrade.UpgradeAwaitingInstallation, "ensure-owner", "--prepare-upgrade")
	recovered := coldUpgradeReceiptBirth(t, ctx, f, prepared.OperationID)
	assertColdUpgradeDistinctBirth(t, original, recovered)
	t.Cleanup(func() {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			// This is presence at cleanup time, never Wait settlement or a hang verdict.
			present, observeErr := processwatch.ProcessPresent(recovered)
			t.Logf("cold predecessor after workflow deadline: present=%t observation_error=%t", present, observeErr != nil)
		}
	})
	completed := upgradedriver.Step(t, ctx, f.Root(), f.RootID(), f.Command, prepared.OperationID, infraupgrade.UpgradeMigrating,
		"ensure-owner", "--complete-upgrade", prepared.OperationID)
	if !completed.Completed {
		t.Fatal("same retained operation did not record completed handoff")
	}
	successor := f.ExecutionTarget(t, ctx)
	assertColdUpgradeDistinctBirth(t, recovered, successor)
	if err := processwatch.WaitProcessAbsent(ctx, recovered); err != nil {
		t.Fatalf("recovered predecessor native closure unverified: %v", err)
	}
	if after := f.Binding(t); after != binding {
		t.Fatal("same-installation cold upgrade rewrote the logical binding")
	}
	if current := f.Preflight(t, ctx); current != originalOwner {
		t.Fatal("cold recovery silently replaced the serving resident")
	}
	upgradedriver.Step(t, ctx, f.Root(), f.RootID(), f.Command, prepared.OperationID, infraupgrade.UpgradeMigrating,
		"ensure-owner", "--complete-upgrade", prepared.OperationID)
	same, err := processidentity.SameProcess(successor, f.ExecutionTarget(t, ctx))
	if err != nil || !same {
		t.Fatalf("completed operation replay started another daemon: same=%t err=%v", same, err)
	}
	t.Log("PASS: public CLI cold predecessor recovery, production resident custody/maintenance, same-operation completed handoff, original closure and replay; no provider task launched")
}

// The private receipt is a test witness, never control authority. Production
// validates its complete enclosing record. Here its exact operation and native
// birth are independently checked while the ordinary target API is fenced.
func coldUpgradeReceiptBirth(t *testing.T, ctx context.Context, f *nativecli.Fixture, operation string) processidentity.ProcessRef {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.Root(), ".supervisor", "bootstrap.pending"))
	if err != nil || len(data) > controlrecord.MaxControlRecordSize {
		t.Fatalf("owned cold receipt unavailable: %v", err)
	}
	var witness struct {
		SchemaVersion int `json:"schema_version"`
		Drain         struct {
			OperationID string `json:"operation_id"`
			Start       struct {
				Version      int    `json:"version"`
				BootID       string `json:"boot_id"`
				PID          int    `json:"pid"`
				ProcessStart string `json:"process_start"`
			} `json:"predecessor_start"`
		} `json:"drain_v1"`
	}
	if err = json.Unmarshal(data, &witness); err != nil || witness.SchemaVersion != task.SchemaVersion || witness.Drain.OperationID != operation || witness.Drain.Start.Version != 1 {
		t.Fatalf("owned cold receipt identity mismatch: %v", err)
	}
	receipt, err := processidentity.NewProcessRef(witness.Drain.Start.PID, witness.Drain.Start.ProcessStart)
	if err != nil {
		t.Fatal(err)
	}
	boot, err := bootid.Current()
	if err != nil || bootid.Compare(witness.Drain.Start.BootID, boot) != bootid.Same {
		t.Fatalf("owned cold receipt boot mismatch: %v", err)
	}
	if present, observeErr := processwatch.ProcessPresent(receipt); observeErr != nil || !present {
		t.Fatalf("owned cold receipt does not identify a live native process: present=%t err=%v", present, observeErr)
	}
	if err = ctx.Err(); err != nil {
		t.Fatal(err)
	}
	return receipt
}

func assertColdUpgradeDistinctBirth(t *testing.T, before, after processidentity.ProcessRef) {
	t.Helper()
	same, err := processidentity.SameProcess(before, after)
	if err != nil || same {
		t.Fatalf("cold upgrade did not produce a fresh native birth: same=%t err=%v", same, err)
	}
}
