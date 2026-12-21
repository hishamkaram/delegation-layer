package receipts

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair/internal/repairfixture"
	fixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func TestRunnerRepairHistoryUsesCanonicalReceiptsWithoutExecutableReads(t *testing.T) {
	fixture := taskfixture.NewHelperAdmissionFixture(t)
	receipt := Record{
		SchemaVersion: task.SchemaVersion, Revision: Revision,
		Supervisor:         fixturegeneration.GenerationBinding(fixture.Store.Root, "historical receipt data"),
		RunnerExecutable:   filepath.Join(t.TempDir(), "absent-old-installation", "delegate-run"),
		ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1,
	}
	data, err := controlrecord.MarshalCanonical(receipt)
	if err != nil {
		t.Fatal(err)
	}
	name := "r-" + taskdigest.ComputeSHA256(data)[:48] + ".json"
	if err = Publish(t.Context(), fixture.Store, name, receipt); err != nil {
		t.Fatal(err)
	}
	paths, err := RecordedPaths(t.Context(), fixture.Store)
	if err != nil || !slices.Equal(paths, []string{receipt.RunnerExecutable}) {
		t.Fatalf("completed installed selection paths=%v err=%v", paths, err)
	}
	// A canonical record under another name is not a completed repair receipt.
	if err = Publish(t.Context(), fixture.Store, "r-invalid.json", receipt); err != nil {
		t.Fatal(err)
	}
	if _, err = RecordedPaths(t.Context(), fixture.Store); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("misnamed receipt authorized another command: %v", err)
	}
}

// A queued command is rewritten on the strength of an earlier repair receipt,
// so a receipt that is visible but cannot be proven durable supplies no path.
func TestRunnerRepairHistorySuppliesOnlyProvenReceipts(t *testing.T) {
	fixture := taskfixture.NewHelperAdmissionFixture(t)
	receipt := Record{
		SchemaVersion: task.SchemaVersion, Revision: Revision,
		Supervisor:         fixturegeneration.GenerationBinding(fixture.Store.Root, "earlier repair generation"),
		RunnerExecutable:   filepath.Join(t.TempDir(), "earlier-installation", "delegate-run"),
		ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1,
	}
	data, err := controlrecord.MarshalCanonical(receipt)
	if err != nil {
		t.Fatal(err)
	}
	name := "r-" + taskdigest.ComputeSHA256(data)[:48] + ".json"
	if err = Publish(t.Context(), fixture.Store, name, receipt); err != nil {
		t.Fatal(err)
	}
	fixture.Store.SetFaultInjector(&repairfixture.ReceiptBarrier{Directory: filepath.Join(fixture.Store.Root, "runner-repair")})
	paths, err := RecordedPaths(t.Context(), fixture.Store)
	fixture.Store.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("unproven repair receipt: paths=%v err=%v, want uncertain durability", paths, err)
	}
	if len(paths) != 0 {
		t.Fatalf("unproven repair receipt supplied replaceable runner paths %v", paths)
	}
	paths, err = RecordedPaths(t.Context(), fixture.Store)
	if err != nil || !slices.Equal(paths, []string{receipt.RunnerExecutable}) {
		t.Fatalf("repair history after the proof succeeds: paths=%v err=%v", paths, err)
	}
}
