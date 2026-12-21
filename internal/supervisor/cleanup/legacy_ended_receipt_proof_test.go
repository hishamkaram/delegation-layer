package cleanup

import (
	"errors"
	"strings"
	"testing"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	pueuefixture "github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// A migration refuses a legacy ended task whose supervisor receipt names
// another job only after proving that receipt: over a failed proof the
// refusal is uncertain durability alone, and once the proof clears the same
// refusal is the migration-required verdict. A report reads the receipt
// without any barrier and refuses the same way.
func TestLegacyEndedTaskReceiptIsProvenBeforeAMigrationRefusal(t *testing.T) {
	store, seed, template := lifecyclefixture.NewAppTestTask(t, false)
	_, meta, err := seed.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request := *template
	request.TaskID = strings.Repeat("6", 32)
	binding := supervisorref.SupervisorRef{ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1, ClientExecutable: "/installed/A/pueue", DaemonExecutable: "/installed/A/pueued", ConfigPath: supervisorroot.ConfigPath(store.Root), ConfigDigest: taskdigest.ComputeSHA256([]byte("A config")), ResolvedConfigSHA256: taskdigest.ComputeSHA256([]byte("A resolved")), Endpoint: "unix:" + store.Root + "/A.sock", ObservedVersion: pueuefixture.FixtureVersion}
	meta.TaskID = request.TaskID
	meta.SpecSHA256 = ""
	meta.SupervisorConfig = binding
	td, err := store.CreateTask(request.TaskID, &request, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	permit, err := td.PrepareSubmission(binding)
	if err != nil {
		t.Fatal(err)
	}
	submit, err := permit.Record()
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(permit.Consume(), permit.Release()); err != nil {
		t.Fatal(err)
	}
	id := int64(7)
	observed := queueobservation.Observation{Matched: true, State: queueprotocol.StateEnded, NumericTaskID: id, Binding: binding, Identity: queueprotocol.Identity{RootID: store.RootID, TaskID: td.TaskID, SpecSHA256: submit.SpecSHA256, MetaSHA256: submit.MetaSHA256, NumericTaskID: &id}}
	receipt, err := observed.Receipt()
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(td.RecordSupervisorReceipt(*receipt), td.Close()); err != nil {
		t.Fatal(err)
	}
	legacy := grouprecord.GroupRequestRecord{RootID: store.RootID, Supervisor: binding}
	// The row names a different job than the receipt, so the receipt refuses it.
	other := queuestatus.Job{ID: id + 1, State: queueprotocol.StateEnded}
	inspect := func(recording scanread.Mode, fault taskdir.FaultInjector) error {
		store.SetFaultInjector(fault)
		defer store.SetFaultInjector(nil)
		return inspectLegacyEndedTask(t.Context(), store, legacy, td.TaskID, other, endedTaskPublished, recording)
	}

	fault := &oneShotRecordProof{armed: true}
	err = inspect(scanread.Record, fault)
	if fault.hits != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, grouprecord.ErrGroupMigrationRequired) {
		t.Fatalf("migration over an unproven receipt = %v after %d failed proofs; want uncertain durability alone", err, fault.hits)
	}
	if err = inspect(scanread.Record, nil); !errors.Is(err, grouprecord.ErrGroupMigrationRequired) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("migration over a proven mismatched receipt = %v; want the migration refusal", err)
	}
	report := &oneShotRecordProof{armed: true}
	if err = inspect(scanread.Observe, report); report.hits != 0 || !errors.Is(err, grouprecord.ErrGroupMigrationRequired) {
		t.Fatalf("report over a mismatched receipt = %v after %d failed proofs; want the refusal and no barrier", err, report.hits)
	}
}

// oneShotRecordProof fails the first acknowledgement of a read record issued
// while it is armed.
type oneShotRecordProof struct {
	faultfixture.BaseFaultInjector
	armed bool
	hits  int
}

func (f *oneShotRecordProof) OnPostLinkDirBarrier(string) error {
	if !f.armed {
		return nil
	}
	f.armed = false
	f.hits++
	return errors.New("injected record acknowledgement failure")
}
