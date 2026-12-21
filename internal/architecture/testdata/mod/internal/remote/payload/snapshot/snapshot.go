// Package snapshot exercises snapshot mark registration.
package snapshot

import (
	"example.test/fixture/internal/taskdir"
)

// Taking the method value does not establish use of the mark.
func snapshotManifest(tx *taskdir.ControlTransaction) {
	_ = tx.Independent
}

func nativeSnapshotFault(tx *taskdir.ControlTransaction, err error) error {
	mark := tx.Independent
	return mark(err)
}
