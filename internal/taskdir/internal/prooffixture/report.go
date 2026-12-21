package prooffixture

import (
	"errors"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// reportProbe records every durability barrier a store announces and
// fails the kinds named in fail. A report must reach none of them.
type reportProbe struct {
	faultfixture.BaseFaultInjector
	events  []string
	fail    []string
	failure error
}

func (p *reportProbe) barrier(kind, path string) error {
	p.events = append(p.events, kind+":"+path)
	if slices.Contains(p.fail, kind) {
		return p.failure
	}
	return nil
}

func (p *reportProbe) OnLockFileBarrier(path string) error {
	return p.barrier("lock-file", path)
}

func (p *reportProbe) OnLockParentDirBarrier(path string) error {
	return p.barrier("lock-parent", path)
}

func (p *reportProbe) OnFlock(string, int) error { return nil }

func (p *reportProbe) OnDirBarrier(path string) error {
	return p.barrier("directory", path)
}

func (p *reportProbe) OnParentDirBarrier(path string) error {
	return p.barrier("parent", path)
}

func (p *reportProbe) OnConnectorVerificationBarrier(path string) error {
	return p.barrier("closure", path)
}

var ErrReportBarrier = errors.New("injected barrier failure")

// FailAll includes lock initialization. Reports open only existing locks.
func FailAll() *reportProbe {
	return Report("lock-file", "lock-parent", "directory", "parent", "closure")
}

func Report(kinds ...string) *reportProbe {
	return &reportProbe{fail: slices.Clone(kinds), failure: ErrReportBarrier}
}
func (p *reportProbe) Events() []string { return slices.Clone(p.events) }
func (p *reportProbe) Clear()           { p.events = nil }
func (p *reportProbe) Recover()         { p.events = nil; p.fail = nil }
