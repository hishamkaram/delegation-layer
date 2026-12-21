package infrastructure

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/instancefile"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/transactionread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/waitinventory"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

var _ pueue.DaemonWaitSettlementOwner = (*daemonWaitOwner)(nil)

func TestObserveDaemonWaitUsesExactBirthAndActualCompletion(t *testing.T) {
	f, done, expected := daemonBirthFixture(t)
	w := f.server.waits
	if err := w.RegisterDaemonWaitBirth(f.root, expected.PID(), done, func() (processidentity.ProcessRef, bool, error) { return expected, true, nil }); err != nil {
		t.Fatal(err)
	}
	owned, closed, err := w.ObserveDaemonWait(t.Context(), f.root, expected)
	if err != nil || !owned || closed {
		t.Fatalf("exact live Wait was not authoritative: owned=%t closed=%t err=%v", owned, closed, err)
	}
	close(done)
	owned, closed, err = w.ObserveDaemonWait(t.Context(), f.root, expected)
	if err != nil || !owned || !closed {
		t.Fatalf("real Wait completion was lost: owned=%t closed=%t err=%v", owned, closed, err)
	}
	// Normal activity prunes done handles. The missing map entry must never be
	// presented as Wait completion, even with exhaustive no-custodian knowledge.
	w.hasActiveWait()
	other := make(chan struct{})
	defer close(other)
	if err = w.RegisterDaemonWait(f.root, expected.PID()+1, other); err != nil {
		t.Fatal(err)
	}
	owned, closed, err = w.ObserveDaemonWait(t.Context(), f.root, expected)
	if err != nil || owned || closed {
		t.Fatalf("pruned predecessor became a fabricated Wait or successor blocker: owned=%t closed=%t err=%v", owned, closed, err)
	}
}

func TestObserveDaemonWaitUnfinishedBirthAndFaultNeverMeanUnowned(t *testing.T) {
	for _, kind := range []string{"pending", "fault", "legacy"} {
		t.Run(kind, func(t *testing.T) {
			f, done, expected := daemonBirthFixture(t)
			fault := errors.New("immutable birth unavailable")
			var err error
			if kind == "legacy" {
				err = f.server.waits.RegisterDaemonWait(f.root, expected.PID(), done)
			} else {
				err = f.server.waits.RegisterDaemonWaitBirth(f.root, expected.PID(), done, func() (processidentity.ProcessRef, bool, error) {
					if kind == "fault" {
						return processidentity.ProcessRef{}, true, fault
					}
					return processidentity.ProcessRef{}, false, nil
				})
			}
			if err != nil {
				t.Fatal(err)
			}
			owned, closed, err := f.server.waits.ObserveDaemonWait(t.Context(), f.root, expected)
			if err == nil || owned || closed || kind == "fault" && !errors.Is(err, fault) || historicalWaitOriginCount(err) != 0 {
				t.Fatalf("uncertain birth became known-unowned: owned=%t closed=%t err=%v", owned, closed, err)
			}
		})
	}
}

// This real-store history fixture has three attempts. Attempt one is an actual
// same-process published/released owner. Attempt two records a known absent
// incarnation (or a fenced unassumed attempt); no child or daemon is launched.
// The current third attempt is published with actual self/native socket facts.
func waitHistoryFixture(t *testing.T, unassumed bool) *ownerServerFixture {
	t.Helper()
	return waitHistoryFixtureWithSecond(t, unassumed, false)
}

func waitHistoryFixtureWithSecond(t *testing.T, unassumed, liveSecond bool) *ownerServerFixture {
	t.Helper()
	return waitHistoryFixtureWithSecondReason(t, unassumed, liveSecond, "")
}

// A nonempty reason replaces the assumed second attempt's serving-release
// fence, modelling a live predecessor whose settlement contradicts release.
func waitHistoryFixtureWithSecondReason(t *testing.T, unassumed, liveSecond bool, reason startupsettlement.Reason) *ownerServerFixture {
	t.Helper()
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	original := f.entry.operation.Intent()
	selected := f.birthContext(t)
	if err := f.server.stopAcceptAndDrain(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.server = nil
	if released, err := f.entry.releaseServingContext(t.Context()); err != nil || !released {
		t.Fatalf("fixture serving release: %t %v", released, err)
	}
	store, err := taskdir.OpenExistingStoreMetadataContext(t.Context(), f.root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	f.entry = &ownedResidentEntry{store: store}
	f.entry.journal, err = openIntentJournal(t.Context(), store, false)
	if err != nil {
		t.Fatal(err)
	}
	var acquired bool
	f.entry.lease, acquired, err = tryAcquireExistingLease(t.Context(), filepath.Join(f.root, instancefile.Name))
	if err != nil || !acquired {
		t.Fatalf("fixture successor lease: %t %v", acquired, err)
	}
	j := f.entry.journal
	second := original
	second.Sequence, second.Epoch = 2, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if unassumed {
		second.AcceptedAt = time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339Nano)
		second.Deadline = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	}
	requireJournalPut(t, j, f.entry.lease, second)
	writeWaitHistorySecond(t, f, second, unassumed, liveSecond, reason)
	third := original
	third.Sequence, third.Epoch = 3, "cccccccccccccccccccccccccccccccc"
	requireJournalPut(t, j, f.entry.lease, third)
	f.entry.operation, err = newRootOwnerOperation(third, selected)
	if err != nil {
		t.Fatal(err)
	}
	reference, err := infrastartup.ReferenceStartup(third)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.entry.assumeAndPublish(t.Context(), reference); err != nil {
		t.Fatal(err)
	}
	f.server, err = newOwnerServer(t.Context(), f.entry, &ownerServerTestHost{})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func writeWaitHistorySecond(t *testing.T, f *ownerServerFixture, intent infrastartup.StartupIntent, unassumed, liveSecond bool, override startupsettlement.Reason) {
	t.Helper()
	j := f.entry.journal
	reference, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	evidence := startupsettlement.Evidence{Intent: intent}
	reason := startupsettlement.UnassumedExpired
	if !unassumed {
		assumption, publication := evidenceForIntent(t, intent)
		if !liveSecond {
			assumption.Process.StartToken = "known-absent-historical-incarnation"
		}
		publication.AssumptionSHA256, err = assumption.Digest(intent)
		if err != nil {
			t.Fatal(err)
		}
		evidence.Assumption, evidence.Publication = &assumption, &publication
		reason = startupsettlement.ServingReleased
		if override != "" {
			reason = override
		}
	}
	record := startupsettlement.Record{Protocol: infraprotocol.RecordProtocolVersion, Startup: reference, ObservedBootID: j.bootID, SettledAt: time.Now().UTC().Format(time.RFC3339Nano), Reason: reason}
	if err = evidence.Bind(&record); err != nil {
		t.Fatal(err)
	}
	if err = evidence.Validate(record); err != nil {
		t.Fatal(err)
	}
	if err = j.withLeaseTransaction(t.Context(), f.entry.lease, func(tx *taskdir.ControlTransaction) error {
		if evidence.Assumption != nil {
			if _, putErr := tx.Put(recordpath.AssumptionName(2), *evidence.Assumption); putErr != nil {
				return putErr
			}
			if _, putErr := tx.Put(recordpath.PublicationName(2), *evidence.Publication); putErr != nil {
				return putErr
			}
		}
		_, putErr := tx.Put(recordpath.SettlementName(2), record)
		return putErr
	}); err != nil {
		t.Fatal(err)
	}
}

func TestObserveDaemonWaitChecksAllRotationsBeyondImmediateRetiredOwner(t *testing.T) {
	for _, unassumed := range []bool{false, true} {
		f := waitHistoryFixture(t, unassumed)
		before := producerBudgetTree(t, f.root)
		expected, err := processidentity.NewProcessRef(101, "predecessor-birth")
		if err != nil {
			t.Fatal(err)
		}
		owned, closed, err := f.server.waits.ObserveDaemonWait(t.Context(), f.root, expected)
		if !errors.Is(err, infraprotocol.ErrOwnerPending) || owned || closed || historicalWaitOriginCount(err) != 1 {
			t.Fatalf("older live owner was lost behind absent/unassumed immediate owner: owned=%t closed=%t err=%v", owned, closed, err)
		}
		if !maps.Equal(before, producerBudgetTree(t, f.root)) {
			t.Fatal("Wait observation changed history or created files")
		}
	}
}

func TestObserveDaemonWaitHistoryFaultCannotGrantNativeFallback(t *testing.T) {
	for _, damaged := range []string{recordpath.IntentName(2), recordpath.AssumptionName(2), recordpath.SettlementName(2)} {
		t.Run(damaged, func(t *testing.T) {
			f := waitHistoryFixture(t, false)
			path := filepath.Join(f.root, "infrastructure", damaged)
			if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			expected, err := processidentity.NewProcessRef(101, "predecessor-birth")
			if err != nil {
				t.Fatal(err)
			}
			owned, closed, err := f.server.waits.ObserveDaemonWait(t.Context(), f.root, expected)
			origins := 0
			if damaged == recordpath.SettlementName(2) {
				// This fault is reached only after the older live custodian.
				origins = 1
			}
			if !errors.Is(err, task.ErrEvidenceFault) || historicalWaitOriginCount(err) != origins || owned || closed {
				t.Fatalf("history fault lost evidence/origin or granted fallback: owned=%t closed=%t origins=%d want=%d err=%v", owned, closed, historicalWaitOriginCount(err), origins, err)
			}
		})
	}
}

func TestObserveDaemonWaitCanceledAndForeignRootCannotGrantFallback(t *testing.T) {
	f, _, expected := daemonBirthFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if owned, closed, err := f.server.waits.ObserveDaemonWait(ctx, f.root, expected); !errors.Is(err, context.Canceled) || owned || closed {
		t.Fatalf("canceled observation granted fallback: %t %t %v", owned, closed, err)
	}
	if owned, closed, err := f.server.waits.ObserveDaemonWait(t.Context(), "/other-root", expected); !errors.Is(err, infraorigin.ErrIdentity) || owned || closed {
		t.Fatalf("foreign observation granted fallback: %t %t %v", owned, closed, err)
	}
}

func TestObserveDaemonWaitFencedUnassumedHistoryCanProveNoCustodian(t *testing.T) {
	f := newOwnerServerFixtureWithSelection(t, &ownerServerTestHost{}, ownerServerFixtureSelection{initial: infrastartup.InitialRuntimeRestart})
	j := f.entry.journal
	intent, err := j.readIntent(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	reference, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	deadline, err := infraprotocol.CanonicalStartupTime(intent.Deadline)
	if err != nil {
		t.Fatal(err)
	}
	record := startupsettlement.Record{
		Protocol: infraprotocol.RecordProtocolVersion, Startup: reference, ObservedBootID: j.bootID,
		SettledAt: deadline.Add(time.Second).UTC().Format(time.RFC3339Nano), Reason: startupsettlement.UnassumedExpired,
	}
	if err = record.Validate(intent); err != nil {
		t.Fatal(err)
	}
	if err = j.control.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		_, putErr := tx.Put(recordpath.SettlementName(1), record)
		return putErr
	}); err != nil {
		t.Fatal(err)
	}
	expected, err := processidentity.NewProcessRef(101, "predecessor-birth")
	if err != nil {
		t.Fatal(err)
	}
	before := producerBudgetTree(t, f.root)
	owned, closed, err := f.server.waits.ObserveDaemonWait(t.Context(), f.root, expected)
	if err != nil || owned || closed {
		t.Fatalf("fenced pre-launch attempt invented Wait custody: %t %t %v", owned, closed, err)
	}
	if !maps.Equal(before, producerBudgetTree(t, f.root)) {
		t.Fatal("no-custodian proof mutated the pre-launch evidence")
	}
}

type waitHistoryDisappearance struct {
	startupread.OwnerReader
	remove func() error
}

func (r *waitHistoryDisappearance) Names(ctx context.Context) ([]string, error) {
	names, err := r.OwnerReader.Names(ctx)
	if err == nil && r.remove != nil {
		remove := r.remove
		r.remove = nil
		err = remove()
	}
	return names, err
}

func TestObserveDaemonWaitListedPublicationDisappearanceIsFault(t *testing.T) {
	f := waitHistoryFixture(t, false)
	j := f.entry.journal
	current, err := infrastartup.ReferenceStartup(f.entry.operation.Intent())
	if err != nil {
		t.Fatal(err)
	}
	journalRecords(t, j, func(tx *taskdir.ControlTransaction, real transactionread.Reader) {
		reader := &waitHistoryDisappearance{OwnerReader: real, remove: func() error {
			return os.Remove(filepath.Join(f.root, "infrastructure", recordpath.PublicationName(2)))
		}}
		err = waitinventory.ObserveCustodians(t.Context(), transactionread.Borrow(tx), reader, j.pin, current, waitinventory.Pending)
	})
	if !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("listed disappearance became partial-before-launch absence: %v", err)
	}
}

type faultingWaitHistoryReader struct {
	startupread.OwnerReader
	failure           error
	assumptionFailure error
}

func (r faultingWaitHistoryReader) ReadIntent(ctx context.Context, name string) (infrastartup.StartupIntent, error) {
	if r.failure != nil {
		return infrastartup.StartupIntent{}, r.failure
	}
	return r.OwnerReader.ReadIntent(ctx, name)
}

func (r faultingWaitHistoryReader) ReadAssumption(ctx context.Context, name string) (infrastartup.StartupAssumption, error) {
	if r.assumptionFailure != nil {
		return infrastartup.StartupAssumption{}, r.assumptionFailure
	}
	return r.OwnerReader.ReadAssumption(ctx, name)
}

func TestObserveDaemonWaitPendingCannotHideIndependentReaderFault(t *testing.T) {
	j, lease := journalFixture(t)
	intent := liveJournalIntent(t, j)
	requireJournalPut(t, j, lease, intent)
	current, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	// The real journal contains only an accepted, not-yet-assumed startup. Its
	// inventory is valid; the injected read failure reaches historical iteration.
	storageFault := errors.New("independent history read failure")
	journalRecords(t, j, func(tx *taskdir.ControlTransaction, real transactionread.Reader) {
		reader := faultingWaitHistoryReader{OwnerReader: real, failure: errors.Join(infraprotocol.ErrOwnerPending, storageFault)}
		err = waitinventory.ObserveCustodians(t.Context(), transactionread.Borrow(tx), reader, j.pin, current, waitinventory.Pending)
	})
	if !errors.Is(err, storageFault) || !errors.Is(err, infraprotocol.ErrOwnerPending) || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("pending hid an independently joined storage fault: %v", err)
	}
}

func TestObserveDaemonWaitPendingCannotDiscardRetainedReaderOwner(t *testing.T) {
	j, lease := journalFixture(t)
	intent := liveJournalIntent(t, j)
	requireJournalPut(t, j, lease, intent)
	current, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	retained := &retainedPreparationTestError{store: j.store, control: j.control, cause: infraprotocol.ErrOwnerPending}
	journalRecords(t, j, func(tx *taskdir.ControlTransaction, real transactionread.Reader) {
		reader := faultingWaitHistoryReader{OwnerReader: real, assumptionFailure: retained}
		err = waitinventory.ObserveCustodians(t.Context(), transactionread.Borrow(tx), reader, j.pin, current, waitinventory.Pending)
	})
	var observed *retainedPreparationTestError
	if !errors.As(err, &observed) || observed != retained || !errors.Is(err, infraprotocol.ErrOwnerPending) {
		t.Fatalf("pending discarded a retained history cleanup owner: %v", err)
	}
}

// A marker is an error-graph node, not an independent leaf or Wait handle.
func historicalWaitOriginCount(err error) int {
	if err == nil {
		return 0
	}
	if _, marked := err.(interface{ HistoricalDaemonWaitPending() }); marked {
		return 1
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		count := 0
		for _, child := range joined.Unwrap() {
			count += historicalWaitOriginCount(child)
		}
		return count
	}
	return historicalWaitOriginCount(errors.Unwrap(err))
}

func TestObserveDaemonWaitPreservesEveryHistoricalPendingOrigin(t *testing.T) {
	f := waitHistoryFixtureWithSecond(t, false, true)
	before := producerBudgetTree(t, f.root)
	expected, err := processidentity.NewProcessRef(101, "predecessor-birth")
	if err != nil {
		t.Fatal(err)
	}
	owned, closed, err := f.server.waits.ObserveDaemonWait(t.Context(), f.root, expected)
	if !errors.Is(err, infraprotocol.ErrOwnerPending) || owned || closed || historicalWaitOriginCount(err) != 2 {
		t.Fatalf("separate native-present historians lost their origin: owned=%t closed=%t origins=%d err=%v", owned, closed, historicalWaitOriginCount(err), err)
	}
	if !prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, infraprotocol.ErrOwnerPending) }) {
		t.Fatalf("origin marker changed pending leaf graph: %v", err)
	}
	if !maps.Equal(before, producerBudgetTree(t, f.root)) {
		t.Fatal("historical pending observation changed records")
	}
}

func TestObserveDaemonWaitLaterFaultRetainsHistoricalPendingOrigin(t *testing.T) {
	f := waitHistoryFixture(t, false)
	// Absence is captured before inventory enumeration. The complete scan must
	// still reject a missing later settlement after observing the live old owner.
	if err := os.Remove(filepath.Join(f.root, "infrastructure", recordpath.SettlementName(2))); err != nil {
		t.Fatal(err)
	}
	before := producerBudgetTree(t, f.root)
	expected, err := processidentity.NewProcessRef(101, "predecessor-birth")
	if err != nil {
		t.Fatal(err)
	}
	owned, closed, err := f.server.waits.ObserveDaemonWait(t.Context(), f.root, expected)
	if !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, infraprotocol.ErrOwnerPending) || historicalWaitOriginCount(err) != 1 || owned || closed {
		t.Fatalf("later fault discarded origin or granted native fallback: owned=%t closed=%t origins=%d err=%v", owned, closed, historicalWaitOriginCount(err), err)
	}
	if !maps.Equal(before, producerBudgetTree(t, f.root)) {
		t.Fatal("faulting historical observation changed records")
	}
}

// uncancelledReader completes every record read although the caller's context
// is canceled, modelling a cancellation that arrives after the last read.
type uncancelledReader struct{ startupread.OwnerReader }

func (r uncancelledReader) Names(ctx context.Context) ([]string, error) {
	return r.OwnerReader.Names(context.WithoutCancel(ctx))
}

func (r uncancelledReader) ReadIntent(ctx context.Context, name string) (infrastartup.StartupIntent, error) {
	return r.OwnerReader.ReadIntent(context.WithoutCancel(ctx), name)
}

func (r uncancelledReader) ReadAssumption(ctx context.Context, name string) (infrastartup.StartupAssumption, error) {
	return r.OwnerReader.ReadAssumption(context.WithoutCancel(ctx), name)
}

func (r uncancelledReader) ReadPublication(ctx context.Context, name string) (infrastartup.OwnerPublication, error) {
	return r.OwnerReader.ReadPublication(context.WithoutCancel(ctx), name)
}

// proofOutcomes names the two final-proof results each cancellation regression
// covers: a healthy proof and one that fails after the callback returned.
var proofOutcomes = []struct {
	name      string
	failProof bool
}{{"healthy proof", false}, {"failed proof", true}}

// unprovenHistoryResult runs use in one historical record transaction of the
// fixture's journal, with record reads that ignore cancellation. failProof
// fails that transaction's final proof.
func unprovenHistoryResult(t *testing.T, f *ownerServerFixture, failProof bool, use func(*taskdir.ControlTransaction, startupread.OwnerReader, taskdir.RootPin) error) error {
	t.Helper()
	f.entry.mu.Lock()
	defer f.entry.mu.Unlock()
	return unprovenJournalResult(t, f.entry.journal, failProof, func() error {
		return f.entry.journal.withHistoricalRecords(t.Context(), func(tx *taskdir.ControlTransaction, reader startupread.OwnerReader, pin taskdir.RootPin) error {
			return use(tx, uncancelledReader{reader}, pin)
		})
	})
}

// unprovenJournalResult runs one journal operation; failProof fails every
// proof barrier of the journal's directory while it runs.
func unprovenJournalResult(t *testing.T, j *intentJournal, failProof bool, run func() error) error {
	t.Helper()
	failures := 0
	if failProof {
		failures = -1
	}
	fault := &servingReleaseProofFault{directory: filepath.Join(j.store.Root, "infrastructure"), failures: failures}
	j.store.SetFaultInjector(fault)
	defer j.store.SetFaultInjector(nil)
	err := run()
	if failProof && fault.calls == 0 {
		t.Fatal("the final proof never ran")
	}
	return err
}

// requireCancellationKept requires the cancellation to reach the caller, with
// uncertain durability exactly when the final proof failed.
func requireCancellationKept(t *testing.T, err error, failProof bool) {
	t.Helper()
	if !errors.Is(err, context.Canceled) || errors.Is(err, prooferr.ErrUncertainDurability) != failProof {
		t.Fatalf("cancellation after unproven reads = %v; want it kept, uncertain durability only over a failed proof (%t)", err, failProof)
	}
}

func canceledContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	return ctx
}

func TestHistoricalCustodiansKeepLateCancellationOverAFailedProof(t *testing.T) {
	for _, tc := range proofOutcomes {
		t.Run(tc.name, func(t *testing.T) {
			// Every predecessor is live and accepted, so the traversal reaches its
			// final cancellation check with every read still unproven.
			f := waitHistoryFixtureWithSecond(t, false, true)
			current, err := infrastartup.ReferenceStartup(f.entry.operation.Intent())
			if err != nil {
				t.Fatal(err)
			}
			ctx := canceledContext(t)
			err = unprovenHistoryResult(t, f, tc.failProof, func(tx *taskdir.ControlTransaction, reader startupread.OwnerReader, pin taskdir.RootPin) error {
				return waitinventory.ObserveCustodians(ctx, transactionread.Borrow(tx), reader, pin, current, func(startupsettlement.Evidence, startupsettlement.Record, string) error { return nil })
			})
			requireCancellationKept(t, err, tc.failProof)
		})
	}
}

func TestAbsentHistoricalCustodianKeepsCancellationOverAFailedProof(t *testing.T) {
	for _, tc := range proofOutcomes {
		t.Run(tc.name, func(t *testing.T) {
			// The second predecessor's recorded incarnation is absent, so its
			// process observation ends in the cancellation check.
			f := waitHistoryFixtureWithSecond(t, false, false)
			current, err := infrastartup.ReferenceStartup(f.entry.operation.Intent())
			if err != nil {
				t.Fatal(err)
			}
			ctx := canceledContext(t)
			err = unprovenHistoryResult(t, f, tc.failProof, func(tx *taskdir.ControlTransaction, reader startupread.OwnerReader, pin taskdir.RootPin) error {
				return waitinventory.ObserveCustodians(ctx, transactionread.Borrow(tx), reader, pin, current, func(startupsettlement.Evidence, startupsettlement.Record, string) error { return nil })
			})
			requireCancellationKept(t, err, tc.failProof)
		})
	}
}
