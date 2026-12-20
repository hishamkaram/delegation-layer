package faultfixture

import (
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Acquisition rejects control lifetime ownership. Unlock optionally fails rollback.
type Acquisition struct {
	BaseFaultInjector
	Reject, Unlock error
}

func (*Acquisition) OnLockFileBarrier(string) error      { return nil }
func (*Acquisition) OnLockParentDirBarrier(string) error { return nil }
func (f *Acquisition) OnFlock(path string, operation int) error {
	if filepath.Base(path) == ".lifetime-owner.lock" && operation&unix.LOCK_EX != 0 {
		return f.Reject
	}
	if filepath.Base(path) == ".maintenance.lock" && operation&unix.LOCK_UN != 0 {
		return f.Unlock
	}
	return nil
}
