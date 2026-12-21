package infrastructure

import (
	"errors"
	"maps"
	"math"
	"path/filepath"
	"testing"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/waitcustody"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

var _ pueue.DaemonWaitRestartCustodyOwner = (*daemonWaitOwner)(nil)

// Issue #215: the daemon's Wait was stranded in a live serving-released
// predecessor. The waitHistory fixture's first attempt is exactly that: a
// released resident whose recorded incarnation (this process) is live.
func TestRuntimeRestartCustodyQualifiesThroughLiveReleasedPredecessor(t *testing.T) {
	f := waitHistoryFixture(t, false)
	before := producerBudgetTree(t, f.root)
	stranded, err := processidentity.NewProcessRef(101, "stranded-daemon-birth")
	if err != nil {
		t.Fatal(err)
	}
	if err = f.server.waits.RequireDaemonWaitCustody(t.Context(), f.root, stranded); !errors.Is(err, waitcustody.ErrDaemonWaitCustody) {
		t.Fatalf("fixture resident unexpectedly owns the stranded Wait: %v", err)
	}
	qualified, err := f.server.waits.RequireRuntimeRestartCustody(t.Context(), f.root, stranded)
	if err != nil || !qualified {
		t.Fatalf("released live predecessor did not qualify restart custody: qualified=%t err=%v", qualified, err)
	}
	// Qualification never implies closure: the predecessor is still live.
	if err = f.server.waits.RequireRuntimeRestartHistoricalClosure(t.Context(), f.root); !errors.Is(err, infraprotocol.ErrOwnerPending) || historicalWaitOriginCount(err) != 1 {
		t.Fatalf("live released predecessor was treated as closed: %v", err)
	}
	if !maps.Equal(before, producerBudgetTree(t, f.root)) {
		t.Fatal("custody qualification changed history or created files")
	}
}

func TestRuntimeRestartCustodyDirectWaitIsNotQualified(t *testing.T) {
	f, done, expected := daemonBirthFixture(t)
	if err := f.server.waits.RegisterDaemonWaitBirth(f.root, expected.PID(), done, func() (processidentity.ProcessRef, bool, error) { return expected, true, nil }); err != nil {
		t.Fatal(err)
	}
	qualified, err := f.server.waits.RequireRuntimeRestartCustody(t.Context(), f.root, expected)
	if err != nil || qualified {
		t.Fatalf("direct Wait custody changed: qualified=%t err=%v", qualified, err)
	}
}

// Without any live historical resident nobody evidently holds the Wait: the
// refusal stays the exact typed sentinel, and closure is already proven.
func TestRuntimeRestartCustodyWithoutLivePredecessorStaysRefused(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	foreign, err := processidentity.NewProcessRef(101, "unowned-daemon-birth")
	if err != nil {
		t.Fatal(err)
	}
	qualified, err := f.server.waits.RequireRuntimeRestartCustody(t.Context(), f.root, foreign)
	if qualified || !waitcustody.Only(err) {
		t.Fatalf("unowned daemon gained restart custody or lost its typed refusal: qualified=%t err=%v", qualified, err)
	}
	if err = f.server.waits.RequireRuntimeRestartHistoricalClosure(t.Context(), f.root); err != nil {
		t.Fatalf("empty history did not prove historical closure: %v", err)
	}
}

// A live predecessor whose settlement is not a serving-release fence
// contradicts its history: it fails closed instead of qualifying or refusing.
func TestRuntimeRestartCustodyLiveUnreleasedPredecessorFailsClosed(t *testing.T) {
	f := waitHistoryFixtureWithSecondReason(t, false, true, startupsettlement.AssumedAbsent)
	stranded, err := processidentity.NewProcessRef(101, "stranded-daemon-birth")
	if err != nil {
		t.Fatal(err)
	}
	qualified, err := f.server.waits.RequireRuntimeRestartCustody(t.Context(), f.root, stranded)
	if qualified || !errors.Is(err, infraorigin.ErrIdentity) || waitcustody.Only(err) {
		t.Fatalf("contradictory live predecessor qualified or became a refusal: qualified=%t err=%v", qualified, err)
	}
}

// custodyProofFault lets the first `pass` infrastructure journal proofs
// succeed and fails every later one; it counts every proof it sees.
type custodyProofFault struct {
	faultfixture.BaseFaultInjector
	directory string
	pass      int
	calls     int
}

func (f *custodyProofFault) OnDirBarrier(path string) error {
	if path != f.directory {
		return nil
	}
	f.calls++
	if f.calls > f.pass {
		return errors.New("injected restart custody proof failure")
	}
	return nil
}

// The released-predecessor count is a positive answer: an unproven history
// read returns none, and the retry after the proof counts the predecessor.
func TestRuntimeRestartReleasedHistoryCountsNothingUnproven(t *testing.T) {
	f := waitHistoryFixture(t, false)
	withUnprovenJournal(f.entry.journal, func() {
		released, err := f.server.waits.releasedHistoricalResidents(t.Context())
		requireUnproven(t, "released history", err)
		if released != 0 {
			t.Fatalf("unproven history counted %d released predecessors", released)
		}
	})
	released, err := f.server.waits.releasedHistoricalResidents(t.Context())
	if err != nil || released != 1 {
		t.Fatalf("released history after the proof: released=%d err=%v", released, err)
	}
}

// Qualification rests on the final serving proof too: when only that proof
// fails, custody is not qualified, and the retry after the proof qualifies.
func TestRuntimeRestartCustodyFinalServingProofFailureDoesNotQualify(t *testing.T) {
	f := waitHistoryFixture(t, false)
	stranded, err := processidentity.NewProcessRef(101, "stranded-daemon-birth")
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(f.root, "infrastructure")
	store := f.entry.journal.store
	// Count the proofs custody and history issue before the serving proof.
	counter := &custodyProofFault{directory: directory, pass: math.MaxInt}
	store.SetFaultInjector(counter)
	custodyErr := f.server.waits.RequireDaemonWaitCustody(t.Context(), f.root, stranded)
	_, historyErr := f.server.waits.releasedHistoricalResidents(t.Context())
	store.SetFaultInjector(nil)
	if !waitcustody.Only(custodyErr) || historyErr != nil {
		t.Fatalf("fixture did not reach the serving proof: custody=%v history=%v", custodyErr, historyErr)
	}
	fault := &custodyProofFault{directory: directory, pass: counter.calls}
	store.SetFaultInjector(fault)
	qualified, err := f.server.waits.RequireRuntimeRestartCustody(t.Context(), f.root, stranded)
	store.SetFaultInjector(nil)
	requireUnproven(t, "restart custody serving proof", err)
	if qualified || fault.calls <= counter.calls {
		t.Fatalf("unproven serving resident qualified restart custody: qualified=%t proofs=%d before=%d", qualified, fault.calls, counter.calls)
	}
	qualified, err = f.server.waits.RequireRuntimeRestartCustody(t.Context(), f.root, stranded)
	if err != nil || !qualified {
		t.Fatalf("restart custody after the proof: qualified=%t err=%v", qualified, err)
	}
}
