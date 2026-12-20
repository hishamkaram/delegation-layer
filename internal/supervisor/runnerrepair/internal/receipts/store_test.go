package receipts

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair/internal/repairfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	fixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// These records exercise the canonical read boundary only. No daemon endpoint,
// executing-image eligibility or native owner permission is claimed by them.
func observationReceipt(store *taskdir.Store) (Record, string) {
	binding := fixturegeneration.GenerationBinding(store.Root, "observation-data")
	digest := strings.Repeat("a", 64) // historical executable identity data
	return Record{SchemaVersion: task.SchemaVersion, Revision: Revision, Supervisor: binding, RunnerExecutable: filepath.Join(store.Root, ".supervisor", "delegate-run"+"-"+digest), RunnerSHA256: digest}, "receipt.json"
}

func TestRunnerRepairReceiptReadDoesNotInitializeNamespace(t *testing.T) {
	fixture := taskfixture.NewHelperAdmissionFixture(t)
	receipt, name := observationReceipt(fixture.Store)
	before := taskfixture.ObservationTree(t, fixture.Store.Root)
	current, err := Current(t.Context(), fixture.Store, name, receipt, scanread.Observe.ControlReading())
	if err != nil || current {
		t.Fatalf("absent receipt read: current=%t error=%v", current, err)
	}
	if !slices.Equal(before, taskfixture.ObservationTree(t, fixture.Store.Root)) {
		t.Fatal("missing receipt observation initialized storage")
	}
}

func TestRunnerRepairReceiptCurrentReadIsObservational(t *testing.T) {
	fixture := taskfixture.NewHelperAdmissionFixture(t)
	receipt, name := observationReceipt(fixture.Store)
	if err := Publish(t.Context(), fixture.Store, name, receipt); err != nil {
		t.Fatal(err)
	}
	before := taskfixture.ObservationTree(t, fixture.Store.Root)
	// Any barrier of the receipt journal fails here, so a current answer shows
	// the report issued none.
	fixture.Store.SetFaultInjector(&repairfixture.ReceiptBarrier{Directory: filepath.Join(fixture.Store.Root, "runner-repair")})
	current, err := Current(t.Context(), fixture.Store, name, receipt, scanread.Observe.ControlReading())
	fixture.Store.SetFaultInjector(nil)
	if err != nil || !current {
		t.Fatalf("canonical receipt was not current: %v", err)
	}
	if !slices.Equal(before, taskfixture.ObservationTree(t, fixture.Store.Root)) {
		t.Fatal("current receipt observation changed storage")
	}
}

// A skipped repair never republishes its receipt, and the receipt is what
// later lets rows rewritten to this runner be rewritten again. So a caller
// that skips on it gets no positive answer until the receipt is proven
// durable, and the retry repeats the proof.
func TestRunnerRepairReceiptCurrentProvesForCallersThatSkipTheRepair(t *testing.T) {
	fixture := taskfixture.NewHelperAdmissionFixture(t)
	receipt, name := observationReceipt(fixture.Store)
	if err := Publish(t.Context(), fixture.Store, name, receipt); err != nil {
		t.Fatal(err)
	}
	fixture.Store.SetFaultInjector(&repairfixture.ReceiptBarrier{Directory: filepath.Join(fixture.Store.Root, "runner-repair")})
	current, err := Current(t.Context(), fixture.Store, name, receipt, taskdir.ProveControlReads)
	fixture.Store.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || current {
		t.Fatalf("skip decision over an unproven receipt: current=%t error=%v, want uncertain durability and no answer", current, err)
	}
	current, err = Current(t.Context(), fixture.Store, name, receipt, taskdir.ProveControlReads)
	if err != nil || !current {
		t.Fatalf("skip decision after the proof: current=%t error=%v", current, err)
	}
}
