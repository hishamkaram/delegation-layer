package receipts

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair/internal/repairfixture"
	fixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// A published repair receipt that differs from the expected one is invalid
// evidence only once the journal read is proven: over a failed proof the
// answer is uncertain durability alone, and after the proof it is the
// evidence fault.
func TestRunnerRepairReceiptMismatchIsRefusedOnlyAfterItsProof(t *testing.T) {
	fixture := taskfixture.NewHelperAdmissionFixture(t)
	receipt, name := observationReceipt(fixture.Store)
	if err := Publish(t.Context(), fixture.Store, name, receipt); err != nil {
		t.Fatal(err)
	}
	// A different, well-formed runner: the receipt read back is not it.
	want := receipt
	want.RunnerSHA256 = strings.Repeat("b", 64)
	want.RunnerExecutable = filepath.Join(fixture.Store.Root, ".supervisor", "delegate-run-"+want.RunnerSHA256)
	if err := validate(fixture.Store.Root, want); err != nil {
		t.Fatalf("expected receipt is not well formed: %v", err)
	}
	fixture.Store.SetFaultInjector(&repairfixture.ReceiptBarrier{Directory: filepath.Join(fixture.Store.Root, "runner-repair")})
	current, err := Current(t.Context(), fixture.Store, name, want, taskdir.ProveControlReads)
	fixture.Store.SetFaultInjector(nil)
	if current || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("mismatch over an unproven receipt: current=%t err=%v; want uncertain durability alone", current, err)
	}
	current, err = Current(t.Context(), fixture.Store, name, want, taskdir.ProveControlReads)
	if current || !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("mismatch over a proven receipt: current=%t err=%v; want the evidence fault", current, err)
	}
}

// A repair receipt stored under a name its content does not hash to is
// invalid history only once the journal read is proven.
func TestRunnerRepairHistoryMisnamedReceiptIsRefusedOnlyAfterItsProof(t *testing.T) {
	fixture := taskfixture.NewHelperAdmissionFixture(t)
	receipt := Record{
		SchemaVersion: task.SchemaVersion, Revision: Revision,
		Supervisor:         fixturegeneration.GenerationBinding(fixture.Store.Root, "misnamed repair generation"),
		RunnerExecutable:   filepath.Join(t.TempDir(), "installation", "delegate-run"),
		ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1,
	}
	if err := Publish(t.Context(), fixture.Store, "r-"+strings.Repeat("0", 48)+".json", receipt); err != nil {
		t.Fatal(err)
	}
	fixture.Store.SetFaultInjector(&repairfixture.ReceiptBarrier{Directory: filepath.Join(fixture.Store.Root, "runner-repair")})
	paths, err := RecordedPaths(t.Context(), fixture.Store)
	fixture.Store.SetFaultInjector(nil)
	if len(paths) != 0 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("misnamed receipt over a failed proof: paths=%v err=%v; want uncertain durability alone", paths, err)
	}
	paths, err = RecordedPaths(t.Context(), fixture.Store)
	if len(paths) != 0 || !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("misnamed receipt over a proven read: paths=%v err=%v; want the evidence fault", paths, err)
	}
}
