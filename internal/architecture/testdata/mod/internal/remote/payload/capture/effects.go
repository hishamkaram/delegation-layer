// Package capture holds proof external-effect fixtures.
package capture

import (
	"context"
	"errors"
	"os"

	"example.test/fixture/internal/remotedata/privatedir"
	"example.test/fixture/internal/taskdir"
)

// createBeforeProof creates a directory from records it has not proven.
func createBeforeProof(tx *taskdir.ControlTransaction, parent *os.Root) (*os.Root, error) {
	if _, err := tx.Put("owner.json", "owner"); err != nil {
		return nil, err
	}
	return privatedir.Open(parent, "task", true) // want "proof/before-effect privatedir.Open acts outside the journal before a checked tx.Prove()"
}

// createAfterProof proves its reads first.
func createAfterProof(tx *taskdir.ControlTransaction, parent *os.Root) (*os.Root, error) {
	if err := tx.Prove(); err != nil {
		return nil, err
	}
	return privatedir.Open(parent, "task", true)
}

// openExisting creates nothing, so it needs no proof.
func openExisting(tx *taskdir.ControlTransaction, parent *os.Root) (*os.Root, error) {
	if _, err := tx.Put("owner.json", "owner"); err != nil {
		return nil, err
	}
	return privatedir.Open(parent, "task", false)
}

// writeBeforeProof writes outside the journal inside a callback.
func writeBeforeProof(ctx context.Context, dir *taskdir.ControlDir, path string) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if _, err := tx.Put("owner.json", "owner"); err != nil {
			return err
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil { // want "proof/before-effect os.WriteFile acts outside the journal before a checked tx.Prove()"
			return err
		}
		return tx.Prove()
	})
}

// writeAfterProof proves inside the callback before writing.
func writeAfterProof(ctx context.Context, dir *taskdir.ControlDir, path string) error {
	return dir.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := tx.Prove(); err != nil {
			return err
		}
		return os.WriteFile(path, nil, 0o600)
	})
}

// writeOutsideTransaction holds no transaction.
func writeOutsideTransaction(path string) error {
	return os.WriteFile(path, nil, 0o600)
}

// Run keeps the fixtures referenced.
func Run(ctx context.Context, dir *taskdir.ControlDir, tx *taskdir.ControlTransaction, parent *os.Root, path string) error {
	_, _ = createBeforeProof(tx, parent)
	_, _ = createAfterProof(tx, parent)
	_, _ = openExisting(tx, parent)
	_ = writeBeforeProof(ctx, dir, path)
	_ = writeAfterProof(ctx, dir, path)
	return writeOutsideTransaction(path)
}

// directoryMissing decides absence of a registered plain filesystem helper.
func directoryMissing(parent *os.Root) bool {
	_, err := privatedir.Open(parent, "task", false)
	return errors.Is(err, os.ErrNotExist)
}

// Missing keeps the fixture referenced.
func Missing(parent *os.Root) bool { return directoryMissing(parent) }
