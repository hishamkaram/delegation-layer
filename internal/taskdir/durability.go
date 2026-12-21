package taskdir

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
)

// Durable carries a value whose source records were made durable by this
// package after they were read, or by their own create-once publication.
//
// A create-once record is visible from its link and durable only after its
// directory barrier, so a reader that refuses, grants, releases, deletes or
// publishes on a record takes a Durable value instead of a plain one. Only
// this package constructs a proven value; the zero value fails closed.
// Absence is never proven here: it stays guarded by the family's lease.
type Durable[T any] struct {
	value  T
	proven bool
}

// Require returns the proven value, or ErrInvalidPermit for a zero Durable.
// The proof covers the records as read: a value that holds pointers shares
// them with every holder, so a consumer reads it and never changes it.
func (d Durable[T]) Require() (T, error) {
	if !d.proven {
		var zero T
		return zero, fmt.Errorf("%w: durability was not proven", task.ErrInvalidPermit)
	}
	return d.value, nil
}

func durable[T any](value T) Durable[T] {
	return Durable[T]{value: value, proven: true}
}

// acknowledgeDirectory proves the directory changes preceding an observation.
// One barrier covers every link already read, or a removal witnessed while
// holding the owning lease. A directory that vanished after the observation
// fails closed. The barrier alone never grants authority over absence.
func (s *Store) acknowledgeDirectory(directory string) error {
	if inj := s.faultInjector; inj != nil {
		if err := inj.OnDirBarrier(directory); err != nil {
			return recordfault.Barrier("", err)
		}
	}
	if err := s.barrierDir(directory); err != nil {
		return recordfault.Barrier("", err)
	}
	return nil
}

// acknowledgeRecord applies the same rule to one named record of this task,
// through the publication hooks its create-once writer uses.
func (td *TaskDir) acknowledgeRecord(name string) error {
	path := filepath.Join(td.Dir, name)
	if inj := td.store.faultInjector; inj != nil {
		if err := inj.OnPostLinkDirBarrier(path); err != nil {
			return recordfault.Barrier("", err)
		}
	}
	if err := td.store.barrierDir(filepath.Dir(path)); err != nil {
		return recordfault.Barrier("", err)
	}
	if inj := td.store.faultInjector; inj != nil {
		return inj.OnAfterLinkDirBarrier(path)
	}
	return nil
}

// visibleRecordRefusal proves a refusal based on records read from dir.
// Missing input, interruption and native read errors alone decide nothing.
// A successful publication supplies its own barrier.
func (s *Store) visibleRecordRefusal(dir string, err error) error {
	if !recordfault.NeedsProof(err) {
		return err
	}
	if proof := s.acknowledgeDirectory(dir); proof != nil {
		return prooferr.JoinOutcome(proof, prooferr.RecordObservation(recordfault.ReadFaults(err)))
	}
	return err
}

// DurableForTest builds a proven value for a fake record store in another
// package's tests. It panics outside a test binary, so production code
// cannot use it to skip the store's proof.
func DurableForTest[T any](value T) Durable[T] {
	if !testing.Testing() {
		panic("taskdir: DurableForTest is only for test binaries")
	}
	return durable(value)
}
