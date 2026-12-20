package prooffixture

import (
	"errors"
	"path/filepath"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// recordProof counts and fails every proof of a record in one directory,
// whether the caller names the record or the directory.
type recordProof struct {
	faultfixture.BaseFaultInjector
	directory string
	proofs    int
}

func (f *recordProof) OnPostLinkDirBarrier(path string) error {
	return f.OnDirBarrier(filepath.Dir(path))
}

func (f *recordProof) OnDirBarrier(path string) error {
	if path != f.directory {
		return nil
	}
	f.proofs++
	return errors.New("injected record proof failure")
}

func FailRecords(directory string) *recordProof { return &recordProof{directory: directory} }
func (f *recordProof) Proofs() int              { return f.proofs }

// oneShotRecord fails the next publication barrier of one record with
// cause, once.
type oneShotRecord struct {
	faultfixture.BaseFaultInjector
	mu     sync.Mutex
	record string
	cause  error
	fired  bool
}

func (f *oneShotRecord) OnPostLinkDirBarrier(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if path != f.record || f.fired {
		return nil
	}
	f.fired = true
	return f.cause
}

func FailOnce(record string, cause error) *oneShotRecord {
	return &oneShotRecord{record: record, cause: cause}
}
