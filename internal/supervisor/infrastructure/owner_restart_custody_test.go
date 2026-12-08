package infrastructure

import (
	"errors"
	"maps"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

var _ pueue.DaemonWaitRestartCustodyOwner = (*daemonWaitOwner)(nil)

// Issue #215: the daemon's Wait was stranded in a live serving-released
// predecessor. The waitHistory fixture's first attempt is exactly that: a
// released resident whose recorded incarnation (this process) is live.
func TestRuntimeRestartCustodyQualifiesThroughLiveReleasedPredecessor(t *testing.T) {
	f := waitHistoryFixture(t, false)
	before := producerBudgetTree(t, f.root)
	stranded, err := lifetime.NewProcessRef(101, "stranded-daemon-birth")
	if err != nil {
		t.Fatal(err)
	}
	if err = f.server.waits.RequireDaemonWaitCustody(t.Context(), f.root, stranded); !errors.Is(err, ErrDaemonWaitCustody) {
		t.Fatalf("fixture resident unexpectedly owns the stranded Wait: %v", err)
	}
	qualified, err := f.server.waits.RequireRuntimeRestartCustody(t.Context(), f.root, stranded)
	if err != nil || !qualified {
		t.Fatalf("released live predecessor did not qualify restart custody: qualified=%t err=%v", qualified, err)
	}
	// Qualification never implies closure: the predecessor is still live.
	if err = f.server.waits.RequireRuntimeRestartHistoricalClosure(t.Context(), f.root); !errors.Is(err, ErrOwnerPending) || historicalWaitOriginCount(err) != 1 {
		t.Fatalf("live released predecessor was treated as closed: %v", err)
	}
	if !maps.Equal(before, producerBudgetTree(t, f.root)) {
		t.Fatal("custody qualification changed history or created files")
	}
}

func TestRuntimeRestartCustodyDirectWaitIsNotQualified(t *testing.T) {
	f, done, expected := daemonBirthFixture(t)
	if err := f.server.waits.RegisterDaemonWaitBirth(f.root, expected.PID(), done, func() (lifetime.ProcessRef, bool, error) { return expected, true, nil }); err != nil {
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
	foreign, err := lifetime.NewProcessRef(101, "unowned-daemon-birth")
	if err != nil {
		t.Fatal(err)
	}
	qualified, err := f.server.waits.RequireRuntimeRestartCustody(t.Context(), f.root, foreign)
	if qualified || !pureDaemonWaitCustody(err) {
		t.Fatalf("unowned daemon gained restart custody or lost its typed refusal: qualified=%t err=%v", qualified, err)
	}
	if err = f.server.waits.RequireRuntimeRestartHistoricalClosure(t.Context(), f.root); err != nil {
		t.Fatalf("empty history did not prove historical closure: %v", err)
	}
}

// A live predecessor whose settlement is not a serving-release fence
// contradicts its history: it fails closed instead of qualifying or refusing.
func TestRuntimeRestartCustodyLiveUnreleasedPredecessorFailsClosed(t *testing.T) {
	f := waitHistoryFixtureWithSecondReason(t, false, true, settlementAssumedAbsent)
	stranded, err := lifetime.NewProcessRef(101, "stranded-daemon-birth")
	if err != nil {
		t.Fatal(err)
	}
	qualified, err := f.server.waits.RequireRuntimeRestartCustody(t.Context(), f.root, stranded)
	if qualified || !errors.Is(err, ErrIdentity) || pureDaemonWaitCustody(err) {
		t.Fatalf("contradictory live predecessor qualified or became a refusal: qualified=%t err=%v", qualified, err)
	}
}

func TestPureDaemonWaitCustodyRequiresExactLeaves(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want bool
	}{
		{"exact", ErrDaemonWaitCustody, true},
		{"joined exact", errors.Join(ErrDaemonWaitCustody, ErrDaemonWaitCustody), true},
		{"joined fault", errors.Join(ErrDaemonWaitCustody, ErrIdentity), false},
		{"busy", ErrOwnerBusy, false},
		{"nil", nil, false},
	} {
		if got := pureDaemonWaitCustody(test.err); got != test.want {
			t.Errorf("%s: got %t want %t", test.name, got, test.want)
		}
	}
}
