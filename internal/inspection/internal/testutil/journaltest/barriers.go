// Package journaltest supplies proof faults and observations shared by
// inspection operation and group journal tests.
package journaltest

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// Barriers counts directory barriers per journal directory and
// fails the ones of a chosen directory after letting some through. It sees
// the directory hooks, where a proof of a journal's records is issued. A lock
// open syncs its own file and parent through a separate hook; that is not a
// proof of records and is not counted here.
type Barriers struct {
	faultfixture.BaseFaultInjector
	FailDir   string
	FailAfter int
	byDir     map[string]int
	total     int
}

// Count returns the number of record barriers issued in dir.
func (b *Barriers) Count(dir string) int { return b.byDir[dir] }

// Total includes the parent directory hooks as well as record barriers.
func (b *Barriers) Total() int { return b.total }

func (b *Barriers) OnDirBarrier(path string) error {
	if b.byDir == nil {
		b.byDir = map[string]int{}
	}
	b.byDir[path]++
	b.total++
	if b.FailDir != "" && path == b.FailDir && b.byDir[path] > b.FailAfter {
		return errors.New("injected migration edge barrier fault")
	}
	return nil
}

func (b *Barriers) OnParentDirBarrier(string) error {
	b.total++
	return nil
}

func WithBarriers(t *testing.T, store *taskdir.Store, failDir string, run func() error) (*Barriers, error) {
	t.Helper()
	return WithInjectedBarriers(t, store, &Barriers{FailDir: failDir}, run)
}

func WithInjectedBarriers(t *testing.T, store *taskdir.Store, barriers *Barriers, run func() error) (*Barriers, error) {
	t.Helper()
	previous := store.FaultInjector()
	store.SetFaultInjector(barriers)
	defer store.SetFaultInjector(previous)
	return barriers, run()
}

// OneShotProof fails the first proof of dir issued once it is armed.
type OneShotProof struct {
	faultfixture.BaseFaultInjector
	Dir   string
	armed bool
	hits  int
}

// Arm makes the next proof of Dir fail.
func (f *OneShotProof) Arm() { f.armed = true }

func (f *OneShotProof) Hits() int { return f.hits }

func (f *OneShotProof) OnDirBarrier(path string) error {
	if !f.armed || path != f.Dir {
		return nil
	}
	f.armed = false
	f.hits++
	return errors.New("injected confirmation prerequisite proof failure")
}

// NthProof fails only the fail-th proof of dir.
type NthProof struct {
	faultfixture.BaseFaultInjector
	Dir  string
	Fail int
	seen int
}

func (f *NthProof) Seen() int { return f.seen }

func (f *NthProof) OnDirBarrier(path string) error {
	if path != f.Dir {
		return nil
	}
	f.seen++
	if f.seen == f.Fail {
		return errors.New("injected maintenance proof failure")
	}
	return nil
}
