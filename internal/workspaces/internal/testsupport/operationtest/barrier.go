package operationtest

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

var errInjectedDescriptionBarrier = errors.New("injected barrier failure")

// BarrierProbe records and fails every barrier: the proof a
// transaction issues for what it verified, and the initialization of a lock
// an open may create. A description reopens existing locks and must reach
// none.
type BarrierProbe struct {
	faultfixture.BaseFaultInjector
	Events []string
}

func (p *BarrierProbe) barrier(kind, path string) error {
	p.Events = append(p.Events, kind+":"+path)
	return errInjectedDescriptionBarrier
}

func (p *BarrierProbe) OnLockFileBarrier(path string) error {
	return p.barrier("lock-file", path)
}

func (p *BarrierProbe) OnLockParentDirBarrier(path string) error {
	return p.barrier("lock-parent", path)
}

func (*BarrierProbe) OnFlock(string, int) error { return nil }

func (p *BarrierProbe) OnDirBarrier(path string) error {
	return p.barrier("directory", path)
}

func (p *BarrierProbe) OnParentDirBarrier(path string) error {
	return p.barrier("parent", path)
}

func (p *BarrierProbe) RequireNone(t *testing.T, report string) {
	t.Helper()
	if len(p.Events) != 0 {
		t.Fatalf("%s reached barriers %v; want none", report, p.Events)
	}
}
