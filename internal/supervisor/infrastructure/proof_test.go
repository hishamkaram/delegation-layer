package infrastructure

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/transactionread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/waitinventory"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/socketfixture"
)

// journalBarrierFault fails the barrier that proves the infrastructure
// journal's records durable.
type journalBarrierFault struct {
	faultfixture.BaseFaultInjector
	directory string
}

func (f *journalBarrierFault) OnDirBarrier(path string) error {
	if path == f.directory {
		return errors.New("injected infrastructure journal barrier failure")
	}
	return nil
}

// withUnprovenJournal runs attempt while the journal's records are visible
// but cannot be proven durable.
func withUnprovenJournal(j *intentJournal, attempt func()) {
	j.store.SetFaultInjector(&journalBarrierFault{directory: filepath.Join(j.pin.Root(), "infrastructure")})
	defer j.store.SetFaultInjector(nil)
	attempt()
}

func requireUnproven(t *testing.T, reader string, err error) {
	t.Helper()
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("%s over an unproven journal = %v, want uncertain durability", reader, err)
	}
}

// Election and settlement decide on these reads, so each returns no record
// until the journal is proven and answers once the proof succeeds.
func TestJournalReadsForElectionProveBeforeAnswering(t *testing.T) {
	fixture := ownerJournal(t)
	j := fixture.journal
	writeOwnerEvidenceFixture(t, j, recordpath.AssumptionName(1), fixture.assumption)
	reference := fixture.assumption.Startup
	launch := contextForJournal(t, j)
	staged, _, err := j.stageContext(t.Context(), launch)
	if err != nil {
		t.Fatal(err)
	}

	withUnprovenJournal(j, func() { requireNoElectionAnswer(t, j, reference, staged) })

	intent, found, err := j.latestIntent(t.Context())
	if err != nil || !found || intent.Sequence != fixture.intent.Sequence {
		t.Fatalf("latest intent after the proof: found=%t err=%v", found, err)
	}
	evidence, settled, err := j.readSettlementEvidence(t.Context(), reference)
	if err != nil || settled != nil || evidence.Assumption == nil || *evidence.Assumption != fixture.assumption {
		t.Fatalf("settlement evidence after the proof: settled=%v err=%v", settled, err)
	}
	record, err := j.readContext(t.Context(), staged)
	if err != nil || !reflect.DeepEqual(record, launch) {
		t.Fatalf("launch context after the proof: %v", err)
	}
}

func requireNoElectionAnswer(t *testing.T, j *intentJournal, reference infrastartup.StartupReference, staged infralaunch.LaunchContextReference) {
	t.Helper()
	intent, found, err := j.latestIntent(t.Context())
	requireUnproven(t, "latest intent", err)
	if found || !reflect.DeepEqual(intent, infrastartup.StartupIntent{}) {
		t.Fatalf("latest intent answered over an unproven journal: found=%t", found)
	}
	evidence, settled, err := j.readSettlementEvidence(t.Context(), reference)
	requireUnproven(t, "settlement evidence", err)
	if settled != nil || evidence.Assumption != nil || !reflect.DeepEqual(evidence.Intent, infrastartup.StartupIntent{}) {
		t.Fatal("settlement evidence answered over an unproven journal")
	}
	record, err := j.readContext(t.Context(), staged)
	requireUnproven(t, "launch context", err)
	if !reflect.DeepEqual(record, infralaunch.LaunchContext{}) {
		t.Fatal("launch context answered over an unproven journal")
	}
}

// The endpoint is bound on the strength of the intent and assumption, so an
// unproven journal binds nothing.
func TestListenEndpointBindsNothingOverAnUnprovenJournal(t *testing.T) {
	fixture := endpointJournalAt(t, socketfixture.TempRoot(t), "")
	j := fixture.journal

	withUnprovenJournal(j, func() {
		endpoint, err := j.listenEndpoint(t.Context(), fixture.lease, fixture.assumption.Startup)
		requireUnproven(t, "endpoint listen", err)
		if endpoint != nil {
			t.Fatal("endpoint bound over an unproven journal")
		}
	})

	if endpoint := createEndpoint(t, fixture); endpoint == nil {
		t.Fatal("endpoint was not bound after the proof")
	}
}

// A resident guard lets a daemon start, and the owner server answers a
// request, on the resident's own startup records. Neither happens until
// those records are proven.
func TestResidentGuardsStartNothingOverAnUnprovenJournal(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	j := f.entry.journal
	grant := &residentGrant{entry: f.entry}
	root := f.entry.operation.Intent().Inputs.Root
	started := 0
	start := func() error { started++; return nil }

	withUnprovenJournal(j, func() {
		requireUnproven(t, "daemon start guard", grant.GuardDaemonStart(t.Context(), root, start))
		requireUnproven(t, "generation commit guard", grant.GuardPrivateGenerationCommit(t.Context(), root, start))
		_, assumption, publication, _, err := f.server.readResident(t.Context())
		requireUnproven(t, "resident records", err)
		if assumption != (infrastartup.StartupAssumption{}) || publication != (infrastartup.OwnerPublication{}) {
			t.Fatal("resident records answered over an unproven journal")
		}
	})
	if started != 0 {
		t.Fatalf("guards ran %d effects over an unproven journal", started)
	}

	if err := grant.GuardDaemonStart(t.Context(), root, start); err != nil {
		t.Fatalf("daemon start guard after the proof: %v", err)
	}
	if err := grant.GuardPrivateGenerationCommit(t.Context(), root, start); err != nil {
		t.Fatalf("generation commit guard after the proof: %v", err)
	}
	if started != 2 {
		t.Fatalf("guards ran %d effects after the proof, want 2", started)
	}
	_, assumption, publication, _, err := f.server.readResident(t.Context())
	if err != nil || assumption == (infrastartup.StartupAssumption{}) || publication == (infrastartup.OwnerPublication{}) {
		t.Fatalf("resident records after the proof: %v", err)
	}
}

// armedDirectoryProof fails every store directory proof issued while armed.
type armedDirectoryProof struct {
	faultfixture.BaseFaultInjector
	armed bool
	hits  int
}

func (f *armedDirectoryProof) OnDirBarrier(string) error {
	if !f.armed {
		return nil
	}
	f.hits++
	return errors.New("injected startup journal proof failure")
}

// refusalOverJournal runs refuse inside one startup journal transaction, with
// fault armed only for that call, and returns the transaction's result.
func refusalOverJournal(t *testing.T, store *taskdir.Store, j *intentJournal, fault *armedDirectoryProof, refuse func(context.Context, *taskdir.ControlTransaction, transactionread.Reader) error) error {
	t.Helper()
	store.SetFaultInjector(fault)
	defer store.SetFaultInjector(nil)
	return j.withRecords(t.Context(), func(tx *taskdir.ControlTransaction, reader transactionread.Reader) error {
		fault.armed = true
		defer func() { fault.armed = false }()
		return refuse(t.Context(), tx, reader)
	})
}

func requireRefusedOnlyAfterProof(t *testing.T, name string, store *taskdir.Store, j *intentJournal, refuse func(context.Context, *taskdir.ControlTransaction, transactionread.Reader) error) {
	t.Helper()
	fault := &armedDirectoryProof{}
	err := refusalOverJournal(t, store, j, fault, refuse)
	if fault.hits == 0 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("%s over a failed proof = %v after %d failed proofs; want uncertain durability alone", name, err, fault.hits)
	}
	cleared := j.withRecords(t.Context(), func(tx *taskdir.ControlTransaction, reader transactionread.Reader) error {
		return refuse(t.Context(), tx, reader)
	})
	if !errors.Is(cleared, task.ErrEvidenceFault) || errors.Is(cleared, prooferr.ErrUncertainDurability) {
		t.Fatalf("%s over a proven read = %v; want the evidence fault", name, cleared)
	}
}

// The current resident's own intent without its assumption is invalid
// custody evidence only once the journal read is proven.
func TestCurrentCustodianWithoutEvidenceIsRefusedOnlyAfterItsProof(t *testing.T) {
	store := journalStore(t)
	j, lease := journalFixtureWithStore(t, store)
	intent := liveJournalIntent(t, j)
	requireJournalPut(t, j, lease, intent)
	current, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	boot, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	requireRefusedOnlyAfterProof(t, "current custodian without evidence", store, j, func(ctx context.Context, tx *taskdir.ControlTransaction, reader transactionread.Reader) error {
		return waitinventory.ObserveCustodian(ctx, transactionread.Borrow(tx), reader, j.pin, current, current.Sequence, boot, waitinventory.Pending)
	})
}

// gappedIntentNames lists one extra intent beyond a missing sequence, so the
// gap is found only after the earlier predecessor's settlement was read.
type gappedIntentNames struct {
	startupread.OwnerReader
	extra string
}

func (r gappedIntentNames) Names(ctx context.Context) ([]string, error) {
	names, err := r.OwnerReader.Names(ctx)
	return append(names, r.extra), err
}

// A gap in the startup sequence found after a predecessor's settlement was
// read is invalid election history only once those reads are proven.
func TestStartupSequenceGapIsRefusedOnlyAfterItsProof(t *testing.T) {
	store := journalStore(t)
	j, lease := journalFixtureWithStore(t, store)
	intent := journalIntent(t, j, 1)
	requireJournalPut(t, j, lease, intent)
	reference, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	deadline, err := infraprotocol.CanonicalStartupTime(intent.Deadline)
	if err != nil {
		t.Fatal(err)
	}
	settlement := startupsettlement.Record{
		Protocol: infraprotocol.RecordProtocolVersion, Startup: reference, ObservedBootID: j.bootID,
		SettledAt: deadline.Add(time.Second).UTC().Format(time.RFC3339Nano), Reason: startupsettlement.UnassumedExpired,
	}
	if err = settlement.Validate(intent); err != nil {
		t.Fatal(err)
	}
	if err = j.control.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		_, putErr := tx.Put(recordpath.SettlementName(1), settlement)
		return putErr
	}); err != nil {
		t.Fatal(err)
	}
	requireRefusedOnlyAfterProof(t, "startup sequence gap", store, j, func(ctx context.Context, tx *taskdir.ControlTransaction, reader transactionread.Reader) error {
		return startupsettlement.RequirePredecessors(ctx, transactionread.Borrow(tx), gappedIntentNames{OwnerReader: reader, extra: recordpath.IntentName(3)}, j.pin, 2)
	})
}

// listJournalEntry places a raw entry in the startup journal directory, as a
// crash or foreign writer could, so only the listing names it.
func listJournalEntry(t *testing.T, store *taskdir.Store, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(store.Root, "infrastructure", name), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// An intent count that disagrees with the elected sequence is decided from
// the listing alone, so it is invalid election history only once the listing
// is proven.
func TestMissingPredecessorIntentIsRefusedOnlyAfterItsProof(t *testing.T) {
	store := journalStore(t)
	j, lease := journalFixtureWithStore(t, store)
	requireJournalPut(t, j, lease, liveJournalIntent(t, j))
	requireRefusedOnlyAfterProof(t, "missing predecessor intent", store, j, func(ctx context.Context, tx *taskdir.ControlTransaction, reader transactionread.Reader) error {
		return startupsettlement.RequirePredecessors(ctx, transactionread.Borrow(tx), reader, j.pin, 2)
	})
}

// A malformed listed intent name is invalid election history only once the
// listing is proven.
func TestMalformedListedPredecessorIsRefusedOnlyAfterItsProof(t *testing.T) {
	store := journalStore(t)
	j, lease := journalFixtureWithStore(t, store)
	requireJournalPut(t, j, lease, liveJournalIntent(t, j))
	listJournalEntry(t, store, "intent-malformed.json")
	requireRefusedOnlyAfterProof(t, "malformed predecessor name", store, j, func(ctx context.Context, tx *taskdir.ControlTransaction, reader transactionread.Reader) error {
		return startupsettlement.RequirePredecessors(ctx, transactionread.Borrow(tx), reader, j.pin, 1)
	})
}

// A malformed listed name in the wait history is invalid custody evidence
// only once the listing is proven.
func TestMalformedListedWaitHistoryIsRefusedOnlyAfterItsProof(t *testing.T) {
	store := journalStore(t)
	j, lease := journalFixtureWithStore(t, store)
	intent := liveJournalIntent(t, j)
	requireJournalPut(t, j, lease, intent)
	current, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	listJournalEntry(t, store, "assumption-malformed.json")
	requireRefusedOnlyAfterProof(t, "malformed wait history name", store, j, func(ctx context.Context, tx *taskdir.ControlTransaction, reader transactionread.Reader) error {
		return waitinventory.ObserveCustodians(ctx, transactionread.Borrow(tx), reader, j.pin, current, waitinventory.Pending)
	})
}

// The latest intent decided over a malformed listed intent name refuses an
// append only once the listing is proven; a failed proof creates nothing.
func TestMalformedListedLatestIntentIsRefusedOnlyAfterItsProof(t *testing.T) {
	store := journalStore(t)
	j, lease := journalFixtureWithStore(t, store)
	first := appendIntentFixture(t, j, 1)
	requireJournalPut(t, j, lease, first)
	listJournalEntry(t, store, "intent-malformed.json")
	next := appendIntentFixture(t, j, 2)
	fault := &armedDirectoryProof{armed: true}
	store.SetFaultInjector(fault)
	created, err := j.putIntent(t.Context(), lease, next)
	store.SetFaultInjector(nil)
	if created || fault.hits == 0 || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("append over an unproven malformed listing: created=%t err=%v after %d failed proofs; want uncertain durability alone", created, err, fault.hits)
	}
	created, err = j.putIntent(t.Context(), lease, next)
	if created || !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("append over a proven malformed listing: created=%t err=%v; want the evidence fault", created, err)
	}
}
