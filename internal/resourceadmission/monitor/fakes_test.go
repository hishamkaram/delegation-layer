package monitor

import (
	"context"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/tickclock"
)

// fakeObserver replays scripted snapshots; the last one repeats.
type fakeObserver struct {
	ticks      []measurement.Snapshot
	targets    []*resourceadmission.Target
	path       measurement.Reading[string]
	untargeted bool
	// precheck overrides the memory-only precheck reading; by default it
	// returns the first scripted memory sample.
	precheck        *measurement.Reading[measurement.HostMemory]
	onMemory        func()
	memoryCalls     int
	membershipCalls int
}

func (f *fakeObserver) hostMemory(context.Context) measurement.Reading[measurement.HostMemory] {
	f.memoryCalls++
	if f.onMemory != nil {
		f.onMemory()
	}
	if f.precheck != nil {
		return *f.precheck
	}
	return f.ticks[0].Memory
}

func (f *fakeObserver) usesTarget() bool { return !f.untargeted }

func (f *fakeObserver) observe(_ context.Context, target *resourceadmission.Target) measurement.Snapshot {
	f.targets = append(f.targets, target)
	return f.ticks[min(len(f.targets)-1, len(f.ticks)-1)]
}

func (f *fakeObserver) membership(context.Context, resourceadmission.Target) measurement.Reading[string] {
	f.membershipCalls++
	return f.path
}

func newTestChecker(t *testing.T, ticks []measurement.Snapshot) (*Checker, *fakeObserver, *tickclock.Clock) {
	t.Helper()
	obs := &fakeObserver{ticks: ticks, path: measurement.Observed("")}
	clk := tickclock.New()
	return newChecker(obs, clk, checkBudget), obs, clk
}
