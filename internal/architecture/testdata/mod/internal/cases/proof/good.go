package proof

import (
	"context"
	"os"

	"example.test/fixture/internal/task/recordfault"

	"example.test/fixture/internal/taskdir"
)

// provenWinner returns the value as data; the caller gets it only after the
// transaction proved.
func provenWinner(ctx context.Context, dir *taskdir.ControlDir) (string, error) {
	run := func(fn func(*taskdir.ControlTransaction) error) error { return dir.WithLock(ctx, fn) }
	return taskdir.ControlValue(run, func(tx *taskdir.ControlTransaction) (string, error) {
		winner := "read"
		return winner, tx.Prove()
	})
}

// assignedProof checks an assigned proof before the effect.
func assignedProof(ctx context.Context, dir *taskdir.ControlDir) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		var owner string
		if err := tx.Read("owner.json", &owner); err != nil {
			return err
		}
		err := tx.Prove()
		if err != nil {
			return err
		}
		return os.WriteFile(owner, nil, 0o600)
	})
}

// refusedThenActs refuses from proven reads; the refusal reads nothing new.
func refusedThenActs(ctx context.Context, dir *taskdir.ControlDir, differs bool) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := tx.Prove(); err != nil {
			return err
		}
		if differs {
			return tx.Refuse(os.ErrExist)
		}
		return os.WriteFile("out", nil, 0o600)
	})
}

// localOutput decodes into its own variable and returns it as data.
func localOutput(ctx context.Context, dir *taskdir.ControlDir) (string, error) {
	run := func(fn func(*taskdir.ControlTransaction) error) error { return dir.WithLock(ctx, fn) }
	return taskdir.ControlValue(run, func(tx *taskdir.ControlTransaction) (string, error) {
		var record string
		err := tx.Read("record.json", &record)
		return record, err
	})
}

// counter's named callback keeps its read local.
type counter struct{}

func (counter) count(tx *taskdir.ControlTransaction) error {
	var record string
	return tx.Read("record.json", &record)
}

// localNamedCallback hands a named callback that writes nothing it does not own.
func localNamedCallback(ctx context.Context, dir *taskdir.ControlDir) error {
	return dir.WithLock(ctx, counter{}.count)
}

// freshCallback acts before reading anything through its runner's fresh
// transaction.
func freshCallback(ctx context.Context, dir *taskdir.ControlDir) error {
	return dir.WithLock(ctx, func(_ *taskdir.ControlTransaction) error {
		return os.WriteFile("out", nil, 0o600)
	})
}

// returnedVerdict returns a record verdict from its callback directly: the
// transaction's failed-proof projection withholds it at run time, so the
// guard no longer requires tx.Refuse.
func returnedVerdict(ctx context.Context, dir *taskdir.ControlDir, want string) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		var owner string
		if err := tx.Read("owner.json", &owner); err != nil {
			return err
		}
		if owner != want {
			return recordfault.ErrIdentityMismatch
		}
		return nil
	})
}

// directProofCheck checks the proof in its condition.
func directProofCheck(ctx context.Context, dir *taskdir.ControlDir) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := tx.Read("owner.json", new(string)); err != nil {
			return err
		}
		if tx.Prove() != nil {
			return ctx.Err()
		}
		return os.Remove("out")
	})
}

// sameProof proves the transaction it read.
func sameProof(a *pair) error {
	if err := a.tx.Read("owner.json", new(string)); err != nil {
		return err
	}
	if err := a.tx.Prove(); err != nil {
		return err
	}
	return os.Remove("out")
}

// boundLocalCallback hands a named callback that writes nothing it does not
// own through a local variable.
func boundLocalCallback(ctx context.Context, dir *taskdir.ControlDir) error {
	f := counter{}.count
	return dir.WithLock(ctx, f)
}

// localDestinations ranges into and points at its own variables.
func localDestinations(ctx context.Context, dir *taskdir.ControlDir, names []string) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		var local string
		for _, local = range names {
		}
		p := &local
		return tx.Read("record.json", p)
	})
}

// aliasedReadProven reads through a bound method value and proves before
// acting.
func aliasedReadProven(ctx context.Context, dir *taskdir.ControlDir) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		read := tx.Read
		if err := read("owner.json", new(string)); err != nil {
			return err
		}
		if err := tx.Prove(); err != nil {
			return err
		}
		return os.Remove("out")
	})
}

// shadowedProofError assigns a distinct shadowed variable between the proof
// and its check.
func shadowedProofError(ctx context.Context, dir *taskdir.ControlDir) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := tx.Read("owner.json", new(string)); err != nil {
			return err
		}
		err := tx.Prove()
		{
			err := ctx.Err()
			_ = err
		}
		if err != nil {
			return err
		}
		return os.Remove("out")
	})
}

func provenAliases(ctx context.Context, dir *taskdir.ControlDir, root *os.Root) error {
	return dir.WithLock(ctx, func(tx recordPointer) error {
		path := recordName(tx)
		target := recordRoot(tx, root)
		if target == nil {
			return os.ErrInvalid
		}
		if err := tx.Prove(); err != nil {
			return err
		}
		return target.Remove(path)
	})
}
