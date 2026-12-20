package pueue

import (
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// publishPrivateMigrationState preserves progress when resuming a journal.
// Other publishers retain their create-once equality checks.
func publishPrivateMigrationState(base string, record migration.Record) error {
	data, err := migrationjournal.Marshal(record)
	if err != nil {
		return err
	}
	return recordfile.Publish(base, migrationjournal.Path(base), data)
}

func clearPrivateMigrationRecord(base string, expected migration.Record) error {
	record, found, err := migrationjournal.Read(base)
	if err != nil || !found {
		return err
	}
	if record != expected {
		return fmt.Errorf("%w: private migration journal changed", protocol.ErrBinding)
	}
	if err = os.Remove(migrationjournal.Path(base)); err != nil && !prooferr.DecisionIs(err, os.ErrNotExist) {
		return fmt.Errorf("%w: remove private migration journal: %w", protocol.ErrConfiguration, err)
	}
	return recordfile.Acknowledge(base)
}

func replacePrivateMigrationRecord(base string, expected, replacement migration.Record) error {
	if err := migrationjournal.ValidateReplacement(expected, replacement); err != nil {
		return err
	}
	return replaceMatchingMigration(base, expected, replacement)
}

func replaceMatchingMigration(base string, expected, replacement migration.Record) error {
	current, found, err := migrationjournal.Read(base)
	if err != nil {
		return err
	}
	if !found || current != expected {
		return fmt.Errorf("%w: private migration journal changed", protocol.ErrBinding)
	}
	data, err := migrationjournal.Marshal(replacement)
	if err != nil {
		return err
	}
	return replacePrivateRecord(base, migrationjournal.Path(base), data)
}

// replacePreparedPrivateMigrationSuccessor changes only the reversible target.
// Phase updates continue through the immutable-identity writer above.
func replacePreparedPrivateMigrationSuccessor(base string, expected migration.Record, successor migration.DaemonIdentity) error {
	if err := migrationjournal.ValidateRetarget(expected, successor); err != nil {
		return err
	}
	replacement := expected
	replacement.Successor = successor
	return replaceMatchingMigration(base, expected, replacement)
}

func appendPrivateMigrationHistory(base string, record migration.Record) error {
	data, present, err := migrationhistory.PrepareAppend(base, record)
	if err != nil {
		return err
	}
	if present {
		// A retried append may find an edge whose replacement never reached
		// its directory barrier. Callers unlink the pending journal next.
		return recordfile.Acknowledge(base)
	}
	return replacePrivateRecord(base, migrationhistory.Path(base), data)
}

func replacePrivateRecord(base, destination string, data []byte) error {
	return recordfile.Replace(base, destination, ".private-migration-", "private migration journal", data, false)
}
