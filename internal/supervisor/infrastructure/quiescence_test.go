package infrastructure

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

var _ pueue.DaemonWaitQuiescenceOwner = (*daemonWaitOwner)(nil)

func TestRootDaemonWaitQuiescenceRequiresActualCurrentWaitCompletion(t *testing.T) {
	f, done, expected := daemonBirthFixture(t)
	w := f.server.waits
	if err := w.RegisterDaemonWait(f.root, expected.PID(), done); err != nil {
		t.Fatal(err)
	}
	pendingErr := w.RequireRootDaemonWaitQuiescence(t.Context(), f.root)
	var origin interface{ RootDaemonWaitQuiescencePending() }
	if !errors.Is(pendingErr, infraprotocol.ErrOwnerPending) || !errors.As(pendingErr, &origin) {
		t.Fatalf("unfinished Wait lost its owner-authenticated pending origin: %v", pendingErr)
	}
	close(done)
	if err := w.RequireRootDaemonWaitQuiescence(t.Context(), f.root); err != nil {
		t.Fatalf("actual Wait completion and clean history refused: %v", err)
	}
	// This observation retains canonical handles; it does not close registration
	// or turn an empty collection into fabricated per-process closure evidence.
	if err := w.requireRegistrationOpen(); err != nil {
		t.Fatal(err)
	}
}

func TestRootDaemonWaitQuiescenceRefusesHistoricalCustodian(t *testing.T) {
	f := waitHistoryFixtureWithSecond(t, false, true)
	if err := f.server.waits.RequireRootDaemonWaitQuiescence(t.Context(), f.root); err == nil {
		t.Fatal("empty current registry hid a live historical custodian")
	}
}

func TestRootDaemonWaitQuiescencePreservesServingAndRegistrationBoundaries(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	w := f.server.waits
	if err := w.RequireRootDaemonWaitQuiescence(t.Context(), "/foreign-root"); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("foreign root borrowed quiescence: %v", err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := w.RequireRootDaemonWaitQuiescence(canceled, f.root); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled observer acquired quiescence: %v", err)
	}
	w.closeRegistration()
	if err := w.RequireRootDaemonWaitQuiescence(t.Context(), f.root); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed registry supplied new Start authority: %v", err)
	}
}

// Canonical recorded history models Home's prior boot/device tuple. Current
// serving uses the real same-process component fixture. This is not a native
// reboot, mount-renumbering experiment, or proof that Home's history is valid.
func TestRootDaemonWaitQuiescenceAcceptsSettledPriorBootDifferentDevice(t *testing.T) {
	f := newPriorBootQuiescenceFixture(t)
	before := producerBudgetTree(t, f.root)
	if err := f.server.waits.RequireRootDaemonWaitQuiescence(t.Context(), f.root); err != nil {
		t.Fatalf("validated prior-boot history with another device tuple blocked quiescence: %v", err)
	}
	if !maps.Equal(before, producerBudgetTree(t, f.root)) {
		t.Fatal("root-wide custody observation changed historical records")
	}
	if err := os.Remove(filepath.Join(f.root, "infrastructure", recordpath.SettlementName(1))); err != nil {
		t.Fatal(err)
	}
	if err := f.server.waits.RequireRootDaemonWaitQuiescence(t.Context(), f.root); err == nil {
		t.Fatal("prior boot/device tuple bypassed its required settlement evidence")
	}
}

func newPriorBootQuiescenceFixture(t *testing.T) *ownerServerFixture {
	t.Helper()
	f := newOwnerServerRoot(t, "", ".qw-")
	root := f.root
	entry := f.entry
	var err error
	entry.store, err = taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	entry.journal, err = openIntentJournal(t.Context(), entry.store, true)
	if err != nil {
		t.Fatal(err)
	}
	var acquired bool
	entry.lease, acquired, err = entry.journal.tryAcquire(t.Context())
	if err != nil || !acquired {
		t.Fatalf("historical fixture lease: acquired=%t err=%v", acquired, err)
	}
	selected := contextForJournal(t, entry.journal)
	selected.OS = runtime.GOOS
	reference, _, err := entry.journal.stageContext(t.Context(), selected)
	if err != nil {
		t.Fatal(err)
	}
	publishPriorBootQuiescenceHistory(t, entry, reference)
	current := liveJournalIntent(t, entry.journal)
	current.Sequence = 2
	current.Epoch = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	current.Inputs.Context = reference
	startupfixture.RefreshIntentDigest(t, &current)
	requireJournalPut(t, entry.journal, entry.lease, current)
	entry.operation, err = newRootOwnerOperation(current, selected)
	if err != nil {
		t.Fatal(err)
	}
	startup, err := infrastartup.ReferenceStartup(current)
	if err != nil {
		t.Fatal(err)
	}
	if err = entry.assumeAndPublish(t.Context(), startup); err != nil {
		t.Fatal(err)
	}
	f.server, err = newOwnerServer(t.Context(), entry, &ownerServerTestHost{})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func publishPriorBootQuiescenceHistory(t *testing.T, entry *ownedResidentEntry, selected infralaunch.LaunchContextReference) {
	t.Helper()
	j := entry.journal
	prior := liveJournalIntent(t, j)
	prior.Inputs.Context = selected
	prior.Inputs.RootDevice ^= 1
	prior.Inputs.BootID = differentQuiescenceBootID(t, j.bootID)
	startupfixture.RefreshIntentDigest(t, &prior)
	assumption, publication := evidenceForIntent(t, prior)
	reference, err := infrastartup.ReferenceStartup(prior)
	if err != nil {
		t.Fatal(err)
	}
	evidence := startupsettlement.Evidence{Intent: prior, Assumption: &assumption, Publication: &publication}
	settlement := startupsettlement.Record{Protocol: infraprotocol.RecordProtocolVersion, Startup: reference, ObservedBootID: j.bootID, SettledAt: time.Now().UTC().Format(time.RFC3339Nano), Reason: startupsettlement.PreviousBoot}
	if err = evidence.Bind(&settlement); err != nil {
		t.Fatal(err)
	}
	if err = evidence.Validate(settlement); err != nil {
		t.Fatal(err)
	}
	// The real historical record cannot be newly elected against today's
	// physical pin. Publish this bounded historical fixture directly through
	// the canonical typed transaction; production read/validation is unchanged.
	err = j.withLeaseTransaction(t.Context(), entry.lease, func(tx *taskdir.ControlTransaction) error {
		_, intentErr := tx.Put(recordpath.IntentName(1), prior)
		_, assumptionErr := tx.Put(recordpath.AssumptionName(1), assumption)
		_, publicationErr := tx.Put(recordpath.PublicationName(1), publication)
		_, settlementErr := tx.Put(recordpath.SettlementName(1), settlement)
		return errors.Join(intentErr, assumptionErr, publicationErr, settlementErr)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func differentQuiescenceBootID(t *testing.T, current string) string {
	t.Helper()
	if bootid.Compare(current, current) != bootid.Same {
		t.Fatal("historical quiescence fixture needs a comparable current boot identity")
	}
	other := current[:len(current)-1] + "0"
	if bootid.Compare(current, other) == bootid.Same {
		other = current[:len(current)-1] + "1"
	}
	return other
}
