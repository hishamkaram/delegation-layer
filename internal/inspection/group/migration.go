package group

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/inspection/group/internal/edgerecord"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/inspectionpath"
)

// PrepareGroupMigration records that a legacy binding is being inspected.
// Replays accept the identical marker. A different successor is recorded
// under its own immutable pending name so a blocked migration cannot wedge a
// later upgrade attempt.
func PrepareGroupMigration(ctx context.Context, store *taskdir.Store, legacy, successor grouprecord.GroupRequestRecord) (resultErr error) {
	if store == nil {
		return errors.New("nil inspection store")
	}
	if err := grouprecord.ValidateStoredGroupRequest(legacy, store.RootID); err != nil {
		return err
	}
	if err := grouprecord.ValidateStoredGroupRequest(successor, store.RootID); err != nil {
		return err
	}
	control, err := openMigrationControl(ctx, store, legacy, true)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, control.Close()) }()
	record, err := edgerecord.New(store.RootID, legacy, successor)
	if err != nil {
		return err
	}
	return control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		return prepareGroupMigrationLocked(tx, store.RootID, legacy, record)
	})
}

func prepareGroupMigrationLocked(tx *taskdir.ControlTransaction, rootID string, legacy grouprecord.GroupRequestRecord, record grouprecord.GroupMigrationRecord) error {
	existingRequest, err := ensureGroupRequest(tx, legacy)
	if err != nil {
		return err
	}
	if validateErr := grouprecord.ValidateStoredGroupRequest(existingRequest, rootID); validateErr != nil {
		return tx.Refuse(prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("invalid migration generation request: %w", validateErr)))
	}
	if !grouprecord.SameGroupRequest(existingRequest, legacy) {
		return tx.Refuse(fmt.Errorf("%w: migration generation request changed", task.ErrEvidenceFault))
	}
	var existing grouprecord.GroupMigrationRecord
	err = tx.Read(groupMigrationRecordName, &existing)
	if task.RecordAbsent(err) {
		_, putErr := tx.Put(groupMigrationRecordName, record)
		return putErr
	}
	if err != nil {
		return err
	}
	if validateErr := edgerecord.Validate(existing, rootID, legacy); validateErr != nil {
		return prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("invalid pending migration marker: %w", validateErr))
	}
	// The caller acts on a replayed marker, and an alternate proposal is
	// valid only beside its primary: either way the primary is proven before
	// this transaction writes or returns.
	if verifyErr := tx.Verify(groupMigrationRecordName, existing); verifyErr != nil {
		return verifyErr
	}
	if existing == record {
		return nil
	}
	_, putErr := tx.Put(edgerecord.PendingName(record.SuccessorSHA256), record)
	return putErr
}

func ensureGroupRequest(tx *taskdir.ControlTransaction, legacy grouprecord.GroupRequestRecord) (grouprecord.GroupRequestRecord, error) {
	var existing grouprecord.GroupRequestRecord
	err := tx.Read(groupRequestRecordName, &existing)
	if err == nil {
		// A proposal is derived from this request: the transaction proves
		// this read before it writes one.
		return existing, nil
	}
	if !task.RecordAbsent(err) {
		return existing, err
	}
	created, putErr := tx.Put(groupRequestRecordName, legacy)
	if putErr != nil {
		return grouprecord.GroupRequestRecord{}, putErr
	}
	if created {
		return legacy, nil
	}
	err = tx.Read(groupRequestRecordName, &existing)
	if err != nil {
		return grouprecord.GroupRequestRecord{}, err
	}
	return existing, nil
}

// CompleteGroupMigration records that the old binding passed inspection and
// the successor generation may be used. It is written before successor group
// creation so a crash after the old endpoint is stopped remains recoverable.
func CompleteGroupMigration(ctx context.Context, store *taskdir.Store, legacy, successor grouprecord.GroupRequestRecord) (resultErr error) {
	if store == nil {
		return errors.New("nil inspection store")
	}
	if err := grouprecord.ValidateStoredGroupRequest(legacy, store.RootID); err != nil {
		return err
	}
	if err := grouprecord.ValidateStoredGroupRequest(successor, store.RootID); err != nil {
		return err
	}
	control, err := openMigrationControl(ctx, store, legacy, false)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, control.Close()) }()
	record, err := edgerecord.New(store.RootID, legacy, successor)
	if err != nil {
		return err
	}
	return control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		return completeGroupMigrationLocked(tx, store.RootID, legacy, record)
	})
}

func completeGroupMigrationLocked(tx *taskdir.ControlTransaction, rootID string, legacy grouprecord.GroupRequestRecord, want grouprecord.GroupMigrationRecord) error {
	var completed grouprecord.GroupMigrationRecord
	err := tx.Read(groupMigrationDoneName, &completed)
	if err == nil {
		if validateErr := edgerecord.Validate(completed, rootID, legacy); validateErr != nil {
			return tx.Refuse(prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("invalid completed group migration marker: %w", validateErr)))
		}
		if completed != want {
			return tx.Refuse(fmt.Errorf("%w: completed group migration edge changed", task.ErrEvidenceFault))
		}
		// The first attempt may have linked this edge before a failed
		// barrier. A replay reports it complete only once it is proven.
		return tx.Verify(groupMigrationDoneName, want)
	}
	if !task.RecordAbsent(err) {
		return err
	}
	prepared, err := exactPreparedGroupMigration(tx, rootID, legacy, want)
	if err != nil {
		return err
	}
	if !prepared {
		return tx.Refuse(fmt.Errorf("%w: exact group migration edge was not prepared", task.ErrEvidenceFault))
	}
	created, err := tx.Put(groupMigrationDoneName, want)
	if err != nil {
		return err
	}
	if !created {
		return tx.Refuse(fmt.Errorf("%w: completed group migration marker was not created", task.ErrEvidenceFault))
	}
	return nil
}

func exactPreparedGroupMigration(tx *taskdir.ControlTransaction, rootID string, legacy grouprecord.GroupRequestRecord, want grouprecord.GroupMigrationRecord) (bool, error) {
	var primary grouprecord.GroupMigrationRecord
	err := tx.Read(groupMigrationRecordName, &primary)
	if err == nil {
		if validateErr := edgerecord.Validate(primary, rootID, legacy); validateErr != nil {
			return false, prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("invalid pending group migration marker: %w", validateErr))
		}
		if primary == want {
			return true, tx.Verify(groupMigrationRecordName, want)
		}
	} else if !task.RecordAbsent(err) {
		return false, err
	}

	var alternate grouprecord.GroupMigrationRecord
	err = tx.Read(edgerecord.PendingName(want.SuccessorSHA256), &alternate)
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if validateErr := edgerecord.Validate(alternate, rootID, legacy); validateErr != nil {
		return false, prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("invalid exact pending group migration marker: %w", validateErr))
	}
	if alternate != want {
		return false, nil
	}
	return true, tx.Verify(edgerecord.PendingName(want.SuccessorSHA256), want)
}

// ReadGroupHead follows completed migration markers from the original journal
// to the latest known supervisor generation. The chain is append-only: each
// source generation owns its own marker, so later upgrades never overwrite an
// earlier migration record.
func ReadGroupHead(ctx context.Context, store *taskdir.Store) (head grouprecord.GroupRequestRecord, migrated bool, resultErr error) {
	if store == nil {
		return grouprecord.GroupRequestRecord{}, false, errors.New("nil inspection store")
	}
	head, err := readGroupRoot(ctx, store)
	if err != nil {
		return grouprecord.GroupRequestRecord{}, false, err
	}
	edges, _, err := readMigrationChain(ctx, store, head, nil)
	if err != nil || len(edges) == 0 {
		return head, false, err
	}
	return edges[len(edges)-1].record.Successor, true, nil
}

// ProveGroupHead is ReadGroupHead for a caller that acts on the head: it
// writes, starts, stops, retires or reports work complete because of it. A
// migrated head rests on completed edges that are visible before they are
// durable, so those edges are proven before the head is returned and a failed
// barrier is prooferr.ErrUncertainDurability. A migrated head whose generation
// journal holds the matching chain proof memo was proven when that journal
// was materialized and issues no barrier. This read writes nothing, so a
// migrated head without the memo has its edges proven on every call. An
// unmigrated head is the root request itself, which has no such witness: it
// is proven by one barrier of the root journal on every call.
func ProveGroupHead(ctx context.Context, store *taskdir.Store) (head grouprecord.GroupRequestRecord, migrated bool, resultErr error) {
	head, migrated, err := ReadGroupHead(ctx, store)
	if err != nil {
		return grouprecord.GroupRequestRecord{}, false, err
	}
	if err = proveGroupHead(ctx, store, head, migrated); err != nil {
		return grouprecord.GroupRequestRecord{}, false, err
	}
	return head, migrated, nil
}

func readGroupRoot(ctx context.Context, store *taskdir.Store) (grouprecord.GroupRequestRecord, error) {
	control, err := store.OpenInspectionGroupContext(ctx, false)
	if err != nil {
		if task.RecordAbsent(err) {
			retained, retainedErr := hasRetainedGroupGeneration(store)
			if retainedErr != nil {
				return grouprecord.GroupRequestRecord{}, retainedErr
			}
			if retained {
				return grouprecord.GroupRequestRecord{}, fmt.Errorf("%w: inspection group root journal is missing", task.ErrEvidenceFault)
			}
		}
		return grouprecord.GroupRequestRecord{}, err
	}
	head, readErr := readGroupRequest(ctx, control)
	closeErr := control.Close()
	if readErr != nil {
		if task.RecordAbsent(readErr) {
			readErr = fmt.Errorf("%w: inspection group request is missing", task.ErrEvidenceFault)
		}
		return grouprecord.GroupRequestRecord{}, errors.Join(readErr, closeErr)
	}
	if closeErr != nil {
		return grouprecord.GroupRequestRecord{}, closeErr
	}
	if err = grouprecord.ValidateStoredGroupRequest(head, store.RootID); err != nil {
		return grouprecord.GroupRequestRecord{}, prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("invalid group head: %w", err))
	}
	return head, nil
}

// GroupHeadMatchesBinding reports whether an inspection journal exists and its
// current logical supervisor is the supplied binding. Installation provenance
// is intentionally ignored; callers use this distinction to reconcile a
// daemon identity drift without stealing a journal whose config or endpoint
// belongs to an older generation.
func GroupHeadMatchesBinding(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef) (present, matches bool, resultErr error) {
	if store == nil {
		return false, false, errors.New("nil inspection store")
	}
	expected, err := expectedGroupRequest(store, binding)
	if err != nil {
		return false, false, err
	}
	head, _, err := ReadGroupHead(ctx, store)
	if task.RecordAbsent(err) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return true, grouprecord.SameGroupRequest(head, expected), nil
}

// GroupMigrationComplete reports whether the exact legacy-to-successor change
// has already passed its safety check.
func GroupMigrationComplete(ctx context.Context, store *taskdir.Store, legacy, successor grouprecord.GroupRequestRecord) (complete bool, resultErr error) {
	if store == nil {
		return false, errors.New("nil inspection store")
	}
	record, found, err := readMigrationRecord(ctx, store, legacy, groupMigrationDoneName)
	if err != nil {
		if task.RecordAbsent(err) {
			return false, nil
		}
		return false, err
	}
	if !found {
		return false, nil
	}
	want, err := edgerecord.New(store.RootID, legacy, successor)
	if err != nil {
		return false, err
	}
	return record == want, nil
}

// HasCompletedGroupMigration reports whether this journal contains a valid
// completed migration marker. The legacy request remains for audit, so callers
// that only need read-only lifecycle status must distinguish retained history
// from pending work without contacting either supervisor.
func HasCompletedGroupMigration(ctx context.Context, store *taskdir.Store) (complete bool, resultErr error) {
	_, complete, resultErr = ReadGroupHead(ctx, store)
	return complete, resultErr
}

// GroupMigrationPending observes the current head's prepare marker through the
// journal owner. Alternate proposals always have a primary prepare marker.
func GroupMigrationPending(ctx context.Context, store *taskdir.Store) (bool, error) {
	successors, err := PreparedGroupMigrationSuccessors(ctx, store)
	return len(successors) != 0, err
}

// PreparedGroupMigrationSuccessors reports primary and alternate proposals
// for the current head. Selection cannot discard a valid later prepared edge.
// It proves nothing: a caller that selects or refuses on the proposals uses
// ProveGroupMigrationSuccessorsOf.
func PreparedGroupMigrationSuccessors(ctx context.Context, store *taskdir.Store) ([]supervisorref.SupervisorRef, error) {
	head, _, err := ReadGroupHead(ctx, store)
	if task.RecordAbsent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return groupMigrationSuccessors(ctx, store, head, reportGroupRecords)
}

// ProveGroupMigrationSuccessorsOf is the acting form for a caller that
// selects or refuses on the proposals under the owner lease and already
// proved head as the current head under it: it returns the proposals only
// once every proposal record it read is proven.
func ProveGroupMigrationSuccessorsOf(ctx context.Context, store *taskdir.Store, head grouprecord.GroupRequestRecord) ([]supervisorref.SupervisorRef, error) {
	return groupMigrationSuccessors(ctx, store, head, proveGroupRecords)
}

// proveGroupRecords runs a read of a group journal for a caller that acts on
// it: the records it reads are proven before it returns.
func proveGroupRecords(ctx context.Context, control *taskdir.ControlDir, fn func(*taskdir.ControlTransaction) error) error {
	return control.ReadWithLock(ctx, taskdir.ProveControlReads, fn)
}

// groupMigrationSuccessors reads the head's proposals through records, a
// report or a proving read.
func groupMigrationSuccessors(ctx context.Context, store *taskdir.Store, head grouprecord.GroupRequestRecord, records func(context.Context, *taskdir.ControlDir, func(*taskdir.ControlTransaction) error) error) (successors []supervisorref.SupervisorRef, resultErr error) {
	control, err := openMigrationControl(ctx, store, head, false)
	if task.RecordAbsent(err) {
		return nil, nil // A completed edge may precede successor group creation.
	}
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, control.Close()) }()
	read := func(fn func(*taskdir.ControlTransaction) error) error { return records(ctx, control, fn) }
	return taskdir.ControlValue(read, func(tx *taskdir.ControlTransaction) ([]supervisorref.SupervisorRef, error) {
		return preparedMigrationSuccessors(tx, store.RootID, head)
	})
}

func preparedMigrationSuccessors(tx *taskdir.ControlTransaction, rootID string, head grouprecord.GroupRequestRecord) ([]supervisorref.SupervisorRef, error) {
	names, err := tx.RecordNames()
	if err != nil {
		return nil, err
	}
	var successors []supervisorref.SupervisorRef
	primary := false
	for _, name := range names {
		if name == groupMigrationDoneName || !strings.HasPrefix(name, edgerecord.Prefix) && name != groupMigrationRecordName {
			continue
		}
		record, readErr := readPreparedGroupMigration(tx, rootID, head, name)
		if readErr != nil {
			return nil, readErr
		}
		primary = primary || name == groupMigrationRecordName
		successors = append(successors, record.Successor.Supervisor)
	}
	if len(successors) != 0 && !primary {
		return nil, tx.Refuse(fmt.Errorf("%w: alternate inspection proposal lacks primary marker", task.ErrEvidenceFault))
	}
	return successors, nil
}

func readPreparedGroupMigration(tx *taskdir.ControlTransaction, rootID string, head grouprecord.GroupRequestRecord, name string) (grouprecord.GroupMigrationRecord, error) {
	var record grouprecord.GroupMigrationRecord
	if err := tx.Read(name, &record); err != nil {
		return record, prooferr.Classify(task.ErrEvidenceFault, err)
	}
	if err := edgerecord.Validate(record, rootID, head); err != nil {
		return record, tx.Refuse(prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("invalid pending group migration: %w", err)))
	}
	if name != groupMigrationRecordName && name != edgerecord.PendingName(record.SuccessorSHA256) {
		return record, tx.Refuse(fmt.Errorf("%w: inspection proposal name does not match its record", task.ErrEvidenceFault))
	}
	return record, nil
}

func readMigrationRecord(ctx context.Context, store *taskdir.Store, legacy grouprecord.GroupRequestRecord, name string) (record grouprecord.GroupMigrationRecord, found bool, resultErr error) {
	control, err := openMigrationControl(ctx, store, legacy, false)
	if err != nil {
		if task.RecordAbsent(err) {
			return grouprecord.GroupMigrationRecord{}, false, nil
		}
		return grouprecord.GroupMigrationRecord{}, false, err
	}
	defer func() { resultErr = errors.Join(resultErr, control.Close()) }()
	err = reportGroupRecords(ctx, control, func(tx *taskdir.ControlTransaction) error {
		return tx.Read(name, &record)
	})
	if err != nil {
		if task.RecordAbsent(err) {
			return grouprecord.GroupMigrationRecord{}, false, nil
		}
		return grouprecord.GroupMigrationRecord{}, false, err
	}
	return record, true, nil
}

func openMigrationControl(ctx context.Context, store *taskdir.Store, legacy grouprecord.GroupRequestRecord, create bool) (*taskdir.ControlDir, error) {
	if store == nil {
		return nil, errors.New("nil inspection store")
	}
	base, err := store.OpenInspectionGroupContext(ctx, false)
	if err == nil {
		existing, readErr := readGroupRequest(ctx, base)
		closeErr := base.Close()
		if readErr == nil && closeErr == nil && grouprecord.SameGroupRequest(existing, legacy) {
			return store.OpenInspectionGroupContext(ctx, create)
		}
		if task.RecordAbsent(readErr) {
			return nil, fmt.Errorf("%w: inspection group root journal is missing", task.ErrEvidenceFault)
		}
		if readErr != nil {
			return nil, errors.Join(readErr, closeErr)
		}
		if closeErr != nil {
			return nil, closeErr
		}
	} else if task.RecordAbsent(err) {
		return nil, fmt.Errorf("%w: inspection group root journal is missing", task.ErrEvidenceFault)
	} else {
		return nil, err
	}
	if !create {
		return store.OpenInspectionGroupGenerationContext(ctx, grouprecord.GroupGeneration(legacy.Supervisor), false)
	}
	// A proposal is written in this generation's journal, so the journal is
	// materialized behind its proven chain first.
	control, _, err := openGenerationJournal(ctx, store, legacy, func(existing grouprecord.GroupRequestRecord) error {
		if !grouprecord.SameGroupRequest(existing, legacy) {
			return fmt.Errorf("%w: migration generation request changed", task.ErrEvidenceFault)
		}
		return nil
	})
	return control, err
}

func hasRetainedGroupGeneration(store *taskdir.Store) (bool, error) {
	if store == nil {
		return false, errors.New("nil inspection store")
	}
	entries, err := os.ReadDir(store.Root)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, inspectionpath.GenerationPrefix) || !inspectionpath.ValidGeneration(strings.TrimPrefix(name, inspectionpath.GenerationPrefix)) {
			continue
		}
		return true, nil
	}
	return false, nil
}

// OpenGroupWithMigration rebinds a stale inspection journal without changing
// its immutable records. A changed supervisor gets a deterministic successor
// directory only after check confirms that the old derived group has no active
// work. The check owns the bounded supervisor transition; callers must hold
// the state-root bootstrap lock while invoking it.
func OpenGroupWithMigration(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, check func(context.Context, grouprecord.GroupRequestRecord) error) (*GroupJournal, error) {
	if ctx == nil {
		return nil, errors.New("nil migration context")
	}
	expected, err := expectedGroupRequest(store, binding)
	if err != nil {
		return nil, err
	}
	legacy, migrated, err := ReadGroupHead(ctx, store)
	if task.RecordAbsent(err) {
		return openGroup(ctx, store, binding)
	}
	if err != nil {
		return nil, err
	}
	if grouprecord.SameGroupRequest(legacy, expected) {
		if !migrated {
			return openGroup(ctx, store, binding)
		}
		return openGroupGeneration(ctx, store, binding, expected)
	}
	if check == nil {
		return nil, fmt.Errorf("%w: changed supervisor identity", grouprecord.ErrGroupMigrationRequired)
	}
	// The check stops, migrates or retires a supervisor because of this
	// head, so the head is proven before the check may act on it.
	if err = proveGroupHead(ctx, store, legacy, migrated); err != nil {
		return nil, err
	}
	checkErr := check(ctx, legacy)
	if checkErr != nil {
		return nil, checkErr
	}
	return openGroupGeneration(ctx, store, binding, expected)
}
