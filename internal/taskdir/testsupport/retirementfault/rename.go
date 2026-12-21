package retirementfault

import (
	"context"
	"errors"
	"os"
	"sync/atomic"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// barrier injects an effect on the first matching directory barrier after
// rename. Counters belong to this attempt and are read by the command tests.
type barrier struct {
	faultfixture.BaseFaultInjector
	directory string
	effect    func(string) error
	failed    atomic.Bool
	reclaimed atomic.Int32
}

func AfterRename(directory string) *barrier {
	return &barrier{directory: directory, effect: func(string) error {
		return errors.New("injected retirement rename barrier fault")
	}}
}

// UnsafeDirectory changes the mode immediately before the first matching barrier.
func UnsafeDirectory(directory string) *barrier {
	return &barrier{directory: directory, effect: func(path string) error { return os.Chmod(path, 0o755) }}
}

// CancelAfterBarrier reports the rename fault before the next task can run.
func CancelAfterBarrier(directory string, cancel context.CancelFunc) *barrier {
	f := AfterRename(directory)
	fail := f.effect
	f.effect = func(path string) error {
		err := fail(path)
		if err != nil {
			cancel()
		}
		return err
	}
	return f
}

func (f *barrier) Failed() bool                            { return f.failed.Load() }
func (f *barrier) Reclaims() int32                         { return f.reclaimed.Load() }
func (f *barrier) OnRetirementRename(string, string) error { return nil }
func (f *barrier) OnRetirementReclaim(string) error {
	f.reclaimed.Add(1)
	return nil
}

func (f *barrier) OnRetirementBarrier(directory string) error {
	if directory == f.directory && f.failed.CompareAndSwap(false, true) {
		return f.effect(directory)
	}
	return nil
}

// RenameThenBarrier fails the first rename and then the first matching
// barrier. An empty directory limits the injection to the rename.
func RenameThenBarrier(directory string) *Sequence {
	return &Sequence{barrier: AfterRename(directory)}
}

type Sequence struct {
	*barrier
	renamed atomic.Bool
}

func (f *Sequence) OnRetirementRename(string, string) error {
	if f.renamed.CompareAndSwap(false, true) {
		return errors.New("injected ordinary retirement rename fault")
	}
	return nil
}

func (f *Sequence) OnRetirementReclaim(string) error { return nil }
