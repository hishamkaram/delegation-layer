// Package proof holds proof and publication fixtures.
package proof

import (
	"context"
	"errors"
	"os"

	"example.test/fixture/internal/task/recordfault"

	"example.test/fixture/internal/task/prooferr"

	tdtask "example.test/fixture/internal/task"
	"example.test/fixture/internal/taskdir"
)

// escapingWinner exposes a value read inside the transaction before its
// final proof.
func escapingWinner(ctx context.Context, dir *taskdir.ControlDir) (string, error) {
	var winner string
	err := dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		winner = "read" // want "proof/callback-output transaction callback assigns caller-owned winner (string)"
		return tx.Prove()
	})
	return winner, err
}

// fakeProof builds a proven value in production code.
func fakeProof() taskdir.Durable[int] {
	return taskdir.DurableForTest(1) // want "proof/durable-for-test taskdir.DurableForTest referenced outside its owners: a fake proof is for test record stores only"
}

// provingRead exposes a value from a proving read before its final proof.
func provingRead(ctx context.Context, dir *taskdir.ControlDir) (bool, error) {
	var found bool
	err := dir.ReadWithLock(ctx, taskdir.ProveControlReads, func(*taskdir.ControlTransaction) error {
		found = true // want "proof/callback-output transaction callback assigns caller-owned found (bool)"
		return nil
	})
	return found, err
}

// ignoredProof proves but ignores the result before an effect.
func ignoredProof(ctx context.Context, dir *taskdir.ControlDir) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := tx.Read("owner.json", new(string)); err != nil {
			return err
		}
		_ = tx.Prove()
		return os.WriteFile("out", nil, 0o600) // want "proof/before-effect os.WriteFile acts outside the journal before a checked tx.Prove()"
	})
}

// uncheckedProof assigns the proof's error and never checks it.
func uncheckedProof(ctx context.Context, dir *taskdir.ControlDir) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := tx.Read("owner.json", new(string)); err != nil {
			return err
		}
		err := tx.Prove()
		return errors.Join(err, os.WriteFile("out", nil, 0o600)) // want "proof/before-effect os.WriteFile acts outside the journal before a checked tx.Prove()"
	})
}

// conditionalProof proves on one path only.
func conditionalProof(ctx context.Context, dir *taskdir.ControlDir, fast bool) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := tx.Read("owner.json", new(string)); err != nil {
			return err
		}
		if !fast {
			if err := tx.Prove(); err != nil {
				return err
			}
		}
		return os.WriteFile("out", nil, 0o600) // want "proof/before-effect os.WriteFile acts outside the journal before a checked tx.Prove()"
	})
}

// proofBeforeRead proves, then reads again before the effect.
func proofBeforeRead(ctx context.Context, dir *taskdir.ControlDir) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := tx.Prove(); err != nil {
			return err
		}
		var owner string
		if err := tx.Read("owner.json", &owner); err != nil {
			return err
		}
		return os.WriteFile(owner, nil, 0o600) // want "proof/before-effect os.WriteFile acts outside the journal before a checked tx.Prove()"
	})
}

// unrelatedProof proves another transaction than the one it read.
func unrelatedProof(read, other *taskdir.ControlTransaction) error {
	if err := other.Prove(); err != nil {
		return err
	}
	return os.WriteFile("out", nil, 0o600) // want "proof/before-effect os.WriteFile acts outside the journal before a checked read.Prove()"
}

// aliasedEffect acts through a local alias of the effect.
func aliasedEffect(ctx context.Context, dir *taskdir.ControlDir) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := tx.Read("owner.json", new(string)); err != nil {
			return err
		}
		write := os.WriteFile
		return write("out", nil, 0o600) // want "proof/before-effect os.WriteFile acts outside the journal before a checked tx.Prove()"
	})
}

// readOutput decodes into a caller-owned record before the final proof.
func readOutput(ctx context.Context, dir *taskdir.ControlDir) (string, error) {
	var record string
	err := dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		return tx.Read("record.json", &record) // want "proof/callback-output transaction callback writes through the address of caller-owned record (string)"
	})
	return record, err
}

// session keeps what its named callback read.
type session struct{ value string }

var lastSeen string

// step is a named proving callback that stores its read in its receiver.
func (s *session) step(tx *taskdir.ControlTransaction) error {
	s.value = "read"                         // want "proof/callback-output transaction callback assigns caller-owned s (*session)"
	return tx.Read("record.json", &lastSeen) // want "proof/callback-output transaction callback writes through the address of caller-owned lastSeen (string)"
}

// namedCallback hands the method value to a proving transaction.
func namedCallback(ctx context.Context, dir *taskdir.ControlDir) (string, error) {
	s := &session{}
	err := dir.WithLock(ctx, s.step)
	return s.value, err
}

// heldTransaction acts with a transaction its caller may have read through.
func heldTransaction(tx *taskdir.ControlTransaction) error {
	return os.WriteFile("out", nil, 0o600) // want "proof/before-effect os.WriteFile acts outside the journal before a checked tx.Prove()"
}

// invertedProof acts only when the proof failed.
func invertedProof(ctx context.Context, dir *taskdir.ControlDir) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := tx.Read("owner.json", new(string)); err != nil {
			return err
		}
		if err := tx.Prove(); err == nil {
			return nil
		}
		return os.Remove("out") // want "proof/before-effect os.Remove acts outside the journal before a checked tx.Prove()"
	})
}

// reassignedProof discards the proof's error before checking it.
func reassignedProof(ctx context.Context, dir *taskdir.ControlDir) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := tx.Read("owner.json", new(string)); err != nil {
			return err
		}
		err := tx.Prove()
		err = nil
		if err != nil {
			return err
		}
		return os.Remove("out") // want "proof/before-effect os.Remove acts outside the journal before a checked tx.Prove()"
	})
}

// pair holds one transaction per value.
type pair struct{ tx *taskdir.ControlTransaction }

// crossProof reads one value's transaction and proves another's.
func crossProof(a, b *pair) error {
	if err := a.tx.Read("owner.json", new(string)); err != nil {
		return err
	}
	if err := b.tx.Prove(); err != nil {
		return err
	}
	return os.Remove("out") // want "proof/before-effect os.Remove acts outside the journal before a checked a.tx.Prove()"
}

// markedVerdict marks a classified verdict independent, so it would
// survive a failed proof.
func markedVerdict(tx *taskdir.ControlTransaction) error {
	if err := tx.Read("owner.json", new(string)); err != nil {
		return tx.Independent(prooferr.Classify(tdtask.ErrEvidenceFault, err)) // want "proof/independent-mark taskdir.ControlTransaction).Independent referenced outside its owners: a fault survives a failed proof only where its owner marks it independent of the records read" "proof/independent-mark marks task.ErrEvidenceFault independent of the records read; mark the fault, then classify it"
	}
	verdict := errors.Join(recordfault.ErrIdentityMismatch, os.ErrClosed)
	return tx.Independent(verdict) // want "proof/independent-mark taskdir.ControlTransaction).Independent referenced outside its owners: a fault survives a failed proof only where its owner marks it independent of the records read" "proof/independent-mark marks recordfault.ErrIdentityMismatch independent of the records read; mark the fault, then classify it"
}

// stash is a named proving callback that stores its read in its receiver.
func (s *session) stash(tx *taskdir.ControlTransaction) error {
	s.value = "read" // want "proof/callback-output transaction callback assigns caller-owned s (*session)"
	return tx.Prove()
}

// boundCallback hands the method value on through a local variable.
func boundCallback(ctx context.Context, dir *taskdir.ControlDir) (string, error) {
	s := &session{}
	f := s.stash
	err := dir.WithLock(ctx, f)
	return s.value, err
}

// rangeOutput ranges into a caller-owned variable before the final proof.
func rangeOutput(ctx context.Context, dir *taskdir.ControlDir, names []string) (string, error) {
	var outer string
	err := dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		for _, outer = range names { // want "proof/callback-output transaction callback assigns caller-owned outer (string)"
		}
		return tx.Prove()
	})
	return outer, err
}

// pointerOutput decodes into a caller-owned record through a local pointer.
func pointerOutput(ctx context.Context, dir *taskdir.ControlDir) (string, error) {
	var outer string
	err := dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		p := &outer // want "proof/callback-output transaction callback writes through the address of caller-owned outer (string)"
		return tx.Read("record.json", p)
	})
	return outer, err
}

// aliasedRead reads through a method value bound to its transaction, then
// acts.
func aliasedRead(ctx context.Context, dir *taskdir.ControlDir) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		read := tx.Read
		if err := read("owner.json", new(string)); err != nil {
			return err
		}
		return os.Remove("out") // want "proof/before-effect os.Remove acts outside the journal before a checked tx.Prove()"
	})
}

// nestedOverwrite discards the proof's error in a nested block before
// checking it.
func nestedOverwrite(ctx context.Context, dir *taskdir.ControlDir) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := tx.Read("owner.json", new(string)); err != nil {
			return err
		}
		err := tx.Prove()
		{
			err = nil
		}
		if err != nil {
			return err
		}
		return os.Remove("out") // want "proof/before-effect os.Remove acts outside the journal before a checked tx.Prove()"
	})
}

// markedNativeVerdict marks a classified verdict through the native mark
// outside its owners.
func markedNativeVerdict(tx *taskdir.ControlTransaction, err error) error {
	return tx.IndependentNative(prooferr.Classify(tdtask.ErrEvidenceFault, err)) // want "proof/independent-mark taskdir.ControlTransaction).IndependentNative referenced outside its owners: only a store primitive's native fault survives a failed proof here; its findings stay withheld" "proof/independent-mark marks task.ErrEvidenceFault independent of the records read; mark the fault, then classify it"
}

func recordName(tx *taskdir.ControlTransaction) string {
	var path string
	if err := tx.Read("owner.json", &path); err != nil {
		return ""
	}
	return path
}

func recordRoot(tx *taskdir.ControlTransaction, root *os.Root) *os.Root {
	if recordName(tx) == "" {
		return nil
	}
	return root
}

// Argument and receiver evaluation happen after the check and before the effect.
func argumentRead(tx *taskdir.ControlTransaction) error {
	if err := tx.Prove(); err != nil {
		return err
	}
	return os.Remove(recordName(tx)) // want "proof/before-effect os.Remove acts outside the journal before a checked tx.Prove()"
}

func receiverRead(tx *taskdir.ControlTransaction, root *os.Root) error {
	if err := tx.Prove(); err != nil {
		return err
	}
	return recordRoot(tx, root).Remove("out") // want "proof/before-effect (*os.Root).Remove acts outside the journal before a checked tx.Prove()"
}

type (
	recordTx      = taskdir.ControlTransaction
	recordPointer = *recordTx
)

func aliasEffect(tx *recordTx) error {
	return os.Remove("out") // want "proof/before-effect os.Remove acts outside the journal before a checked tx.Prove()"
}

func aliasCallback(ctx context.Context, dir *taskdir.ControlDir) error {
	var winner string
	return dir.WithLock(ctx, func(tx recordPointer) error {
		return tx.Read("record.json", &winner) // want "proof/callback-output transaction callback writes through the address of caller-owned winner (string)"
	})
}

func packageOutput(ctx context.Context, dir *taskdir.ControlDir) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		tdtask.Global = "pending"                     // want "proof/callback-output transaction callback assigns caller-owned Global (string)"
		return tx.Read("record.json", &tdtask.Global) // want "proof/callback-output transaction callback writes through the address of caller-owned Global (string)"
	})
}
