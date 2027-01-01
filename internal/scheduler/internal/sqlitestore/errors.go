package sqlitestore

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Sanitized refusal reasons. Each joins an existing error class so callers
// classify the whole error, never the text. The message is what people read.
var (
	errNotInitialized = &compatibilityRefusalError{
		classification: CompatibilityAbsent,
		message:        "This state root has no saved schedules; check --root.",
		cause:          fmt.Errorf("%w: scheduler database is not initialized", fs.ErrNotExist),
	}
	errForeignDatabase = &compatibilityRefusalError{
		classification: CompatibilityIncompatible,
		message:        foreignDatabaseMessage,
		cause:          fmt.Errorf("%w: database is not a scheduler database", taskfault.ErrUnsupportedSchema),
	}
	errNewerSchema = &compatibilityRefusalError{
		classification: CompatibilityNewerSchema,
		message:        "The schedule database has a newer format than this Delegate version knows. Use the Delegate version that wrote it or a newer one. If another program changed the file, restore it from a backup.",
		cause:          fmt.Errorf("%w: scheduler database schema is newer than this build", taskfault.ErrUnsupportedSchema),
	}
	errJournalMode = &compatibilityRefusalError{
		classification: CompatibilityIncompatible,
		message:        "The schedule database does not use the journal mode that Delegate needs: another program changed it, or it is damaged. Restore it from a backup.",
		cause:          fmt.Errorf("%w: scheduler database journal mode is unsupported", taskfault.ErrUnsupportedSchema),
	}
	errSchemaMismatch = &compatibilityRefusalError{
		classification: CompatibilityIncompatible,
		message:        "The schedule database does not have the structure that Delegate created: another program changed it, or it is damaged. Restore it from a backup.",
		cause:          fmt.Errorf("%w: scheduler database schema objects do not match", task.ErrInvariantFault),
	}
	errRootMismatch = &compatibilityRefusalError{
		classification: CompatibilityIncompatible,
		message:        "The schedule database belongs to another state root. Check --root, or restore the database of this state root from a backup.",
		cause:          fmt.Errorf("%w: scheduler database belongs to another state root", taskfault.ErrIdentityMismatch),
	}
	errUnsafeFile = &compatibilityRefusalError{
		classification: CompatibilityIncompatible,
		message: "Delegate refuses the schedule database: in the state root, .scheduler must be a directory that belongs to you with mode 0700, " +
			"and its schedules.sqlite a regular file that belongs to you with mode 0600. Correct the one that differs.",
		cause: fmt.Errorf("%w: scheduler path has an unsafe owner, mode, or type", task.ErrEvidenceFault),
	}
	errConnectionConfig = &explainedError{
		message: "SQLite did not accept the connection settings that Delegate needs. Report this failure.",
		cause:   fmt.Errorf("%w: scheduler connection settings do not match", task.ErrInvariantFault),
	}
	errCommitOutcomeUnknown = errors.New("scheduler commit outcome is unknown")
)

const (
	foreignDatabaseMessage = "The file schedules.sqlite in the state root is not a Delegate schedule database, or it is damaged. Restore it from a backup."
	// Opening the store for writes undoes the change; a read-only one cannot.
	interruptedChangeMessage = "An interrupted change to the schedule database must be undone before a read, which cannot write. Start the scheduler with delegate scheduler serve, then run the read again."
	corruptDatabaseMessage   = "The schedule database is damaged. Restore it from a backup."
)

// explainedError gives a class of SQLite fault its public text. It is no
// compatibility finding, so CompatibilityOf still judges each cause below it.
type explainedError struct {
	message string
	cause   error
}

func (e *explainedError) Error() string       { return e.cause.Error() }
func (e *explainedError) Unwrap() error       { return e.cause }
func (e *explainedError) explanation() string { return e.message }

// Explain states what the storage found wrong with the schedule database, and
// one next step. It has no path, and is empty unless one finding is the whole
// error: no other package can know the cause behind an error class.
func Explain(err error) string {
	var known interface {
		error
		explanation() string
	}
	if !errors.As(err, &known) || !prooferr.Explains(known, err) {
		return ""
	}
	return known.explanation()
}

// classify maps SQLite result codes to the existing error classes, keeping the
// driver error in the chain.
func classify(err error) error {
	var sqliteErr *sqlite.Error
	if err == nil || !errors.As(err, &sqliteErr) {
		return err
	}
	code := sqliteErr.Code()
	switch code & 0xff {
	case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED:
		return fmt.Errorf("%w: %w", task.ErrLockBusy, err)
	case sqlite3.SQLITE_READONLY:
		refused := fmt.Errorf("%w: scheduler database is read-only: %w", fs.ErrPermission, err)
		if code == sqlite3.SQLITE_READONLY_ROLLBACK {
			return &explainedError{message: interruptedChangeMessage, cause: refused}
		}
		return refused
	case sqlite3.SQLITE_CORRUPT:
		return &explainedError{message: corruptDatabaseMessage, cause: prooferr.Classify(task.ErrInvariantFault, err)}
	case sqlite3.SQLITE_NOTADB:
		return &explainedError{message: foreignDatabaseMessage, cause: fmt.Errorf("%w: %w", errForeignDatabase, err)}
	case sqlite3.SQLITE_CONSTRAINT:
		if code == sqlite3.SQLITE_CONSTRAINT_UNIQUE || code == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY {
			return fmt.Errorf("%w: %w", contract.ErrConflict, err)
		}
		return prooferr.Classify(task.ErrInvariantFault, err)
	default:
		return err
	}
}

// interrupted reports SQLite's interrupted result. The driver interrupts a
// connection only for the ended context of a statement running on it.
func interrupted(err error) bool {
	var result interface{ Code() int }
	return errors.As(err, &result) && result.Code()&0xff == sqlite3.SQLITE_INTERRUPT
}

// alreadyRolledBack reports a rollback that found nothing left to undo.
// SQLite itself undoes the whole transaction when it interrupts a write, and
// SQLITE_ERROR from ROLLBACK means only that no transaction is active.
func alreadyRolledBack(err error) bool {
	var result interface{ Code() int }
	return errors.Is(err, sql.ErrTxDone) || (errors.As(err, &result) && result.Code() == sqlite3.SQLITE_ERROR)
}

// Compatibility is a passive assessment, not permission to migrate or execute.
type Compatibility string

const (
	CompatibilityAbsent                Compatibility = "absent"
	CompatibilityCompatible            Compatibility = "compatible"
	CompatibilityMigrationRequired     Compatibility = "migration_required"
	CompatibilityNewerSchema           Compatibility = "newer_schema"
	CompatibilityIncompatible          Compatibility = "incompatible"
	CompatibilityObservationIncomplete Compatibility = "observation_incomplete"
)

// CompatibilityOf classifies every cause, including wrapped and joined errors.
// An unrecognized observation/cleanup fault prevents a definitive assessment.
func CompatibilityOf(err error) Compatibility {
	if err == nil {
		return CompatibilityCompatible
	}
	// Only this node is authoritative here. A nested finding must not bypass
	// other joined causes, including an unknown observation or close failure.
	if finding, ok := err.(compatibilityFinding); ok {
		return finding.schedulerCompatibility()
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		return compatibilityOfCauses(joined.Unwrap())
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		if cause := wrapped.Unwrap(); cause != nil {
			return CompatibilityOf(cause)
		}
	}
	if task.RecordAbsent(err) {
		return CompatibilityAbsent
	}
	if errors.Is(err, contract.ErrMigrationRequired) {
		return CompatibilityMigrationRequired
	}
	return CompatibilityObservationIncomplete
}

// compatibilityFinding is an owner-local capability on the current error
// node. Its private method keeps classification authority inside storage.
type compatibilityFinding interface {
	schedulerCompatibility() Compatibility
}

// A refusal owns a definitive storage finding; its underlying domain error
// stays in the chain for existing callers.
type compatibilityRefusalError struct {
	classification Compatibility
	message        string
	cause          error
}

func (e *compatibilityRefusalError) Error() string                         { return e.cause.Error() }
func (e *compatibilityRefusalError) Unwrap() error                         { return e.cause }
func (e *compatibilityRefusalError) explanation() string                   { return e.message }
func (e *compatibilityRefusalError) schedulerCompatibility() Compatibility { return e.classification }

func compatibilityOfCauses(causes []error) Compatibility {
	var result Compatibility
	for _, cause := range causes {
		if cause == nil {
			continue
		}
		observed := CompatibilityOf(cause)
		if observed == CompatibilityObservationIncomplete || (result != "" && result != observed) {
			return CompatibilityObservationIncomplete
		}
		result = observed
	}
	if result == "" {
		return CompatibilityObservationIncomplete
	}
	return result
}
