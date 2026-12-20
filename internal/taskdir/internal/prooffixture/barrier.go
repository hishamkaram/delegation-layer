package prooffixture

import (
	"errors"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// BarrierFault fails the publication barrier of exact records and the
// directory barrier of exact directories while armed.
type BarrierFault struct {
	faultfixture.BaseFaultInjector
	mu          sync.Mutex
	records     map[string]bool
	directories map[string]bool
	failures    int
}

func Fail(records, directories []string) *BarrierFault {
	f := &BarrierFault{records: map[string]bool{}, directories: map[string]bool{}}
	for _, record := range records {
		f.records[record] = true
	}
	for _, directory := range directories {
		f.directories[directory] = true
	}
	return f
}

func (f *BarrierFault) fail(match bool) error {
	if !match {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failures++
	return errors.New("injected proof barrier fault")
}

func (f *BarrierFault) OnPostLinkDirBarrier(path string) error { return f.fail(f.records[path]) }

func (f *BarrierFault) OnDirBarrier(path string) error { return f.fail(f.directories[path]) }

func (f *BarrierFault) Failures() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.failures
}
