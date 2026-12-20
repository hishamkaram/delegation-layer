// Package inventory owns the root registry that binds task admissions to workspaces.
package inventory

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	inventoryrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/inventory/record"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
	"github.com/hishamkaram/delegation-layer/internal/workspace/internal/recordname"
)

// Bind adds a task to an existing workspace after verifying the original pair.
func Bind(ctx context.Context, store *taskdir.Store, request registrationcontract.ResourceRequest, taskID, requestSHA256 string) (resultErr error) {
	registry, err := store.OpenWorkspaceRegistry(ctx, false)
	if err != nil {
		if task.RecordAbsent(err) {
			return prooferr.Classify(task.ErrEvidenceFault, err)
		}
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, registry.Close()) }()
	verdict, err := wrecord.LockedValue(ctx, registry, func(tx *taskdir.ControlTransaction) (inventoryVerdict, error) {
		workspace, readErr := readCanonicalWorkspaceInventoryTx(tx, request.WorkspaceID, request.RootID)
		if readErr != nil {
			return inventoryMatches, readErr
		}
		if !inventoryMatchesRequest(workspace, request) {
			return inventoryIdentityMismatch, nil
		}
		outcome, bindErr := ensureTaskInventoryTx(tx, request.RootID, taskID, request.WorkspaceID, requestSHA256, true)
		return outcome.verdict, bindErr
	})
	if err != nil {
		return err
	}
	return verdict.err()
}

// Establish elects the task winner and pairs its workspace in the same registry transaction.
func Establish(ctx context.Context, store *taskdir.Store, request registrationcontract.ResourceRequest) (winner inventoryrecord.Record, resultErr error) {
	registry, err := store.OpenWorkspaceRegistry(ctx, true)
	if err != nil {
		return winner, err
	}
	defer func() { resultErr = errors.Join(resultErr, registry.Close()) }()
	outcome, err := wrecord.LockedValue(ctx, registry, func(tx *taskdir.ControlTransaction) (inventoryOutcome, error) {
		return establishResourceInventoryTx(tx, request)
	})
	if err == nil {
		err = outcome.verdict.err()
	}
	if err != nil {
		return inventoryrecord.Record{}, err
	}
	return outcome.winner, nil
}

// inventoryVerdict is what a task inventory transaction decided from its
// reads. It becomes an error only after the transaction, its final proof
// included, succeeded: an unproven witness is never a public request
// conflict or identity mismatch.
type inventoryVerdict int

const (
	inventoryMatches inventoryVerdict = iota
	inventoryDifferentRequest
	inventoryIdentityMismatch
)

func (v inventoryVerdict) err() error {
	switch v {
	case inventoryDifferentRequest:
		return task.ErrRequestConflict
	case inventoryIdentityMismatch:
		return errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch)
	case inventoryMatches:
		return nil
	default:
		return task.ErrInvariantFault
	}
}

// inventoryOutcome is a task inventory winner and the verdict on it.
type inventoryOutcome struct {
	winner  inventoryrecord.Record
	verdict inventoryVerdict
}

// establishResourceInventoryTx publishes the task's workspace inventory. A
// winner with any verdict but a match publishes nothing.
func establishResourceInventoryTx(tx *taskdir.ControlTransaction, request registrationcontract.ResourceRequest) (inventoryOutcome, error) {
	outcome, err := ensureTaskInventoryTx(tx, request.RootID, request.TaskID, request.WorkspaceID, request.RequestSHA256, false)
	if err != nil || outcome.verdict != inventoryMatches {
		return outcome, err
	}
	workspaceName := WorkspaceName(outcome.winner.WorkspaceID)
	if _, err = tx.Put(workspaceName, outcome.winner); err != nil {
		return outcome, err
	}
	return outcome, tx.Verify(workspaceName, outcome.winner)
}

// ensureTaskInventoryTx creates or reads the task's inventory winner and
// returns its verdict as data: the read is unproven until the transaction's
// final proof, and only then may the caller turn the verdict into an error.
func ensureTaskInventoryTx(tx *taskdir.ControlTransaction, rootID, taskID, workspaceID, requestSHA256 string, requireWorkspaceMatch bool) (inventoryOutcome, error) {
	if err := errors.Join(recordid.ValidateRootID(rootID), recordid.ValidateTaskID(taskID), recordid.ValidateTaskID(workspaceID), taskdigest.ValidateSHA256(requestSHA256)); err != nil {
		return inventoryOutcome{}, err
	}
	name := TaskName(taskID)
	var winner inventoryrecord.Record
	readErr := tx.Read(name, &winner)
	if task.RecordAbsent(readErr) {
		winner = inventoryrecord.Record{
			SchemaVersion: task.SchemaVersion,
			RootID:        rootID,
			WorkspaceID:   workspaceID,
			TaskID:        taskID,
			RequestSHA256: requestSHA256,
		}
		if _, err := tx.Put(name, winner); err != nil {
			return inventoryOutcome{}, err
		}
	} else if readErr != nil {
		return inventoryOutcome{}, wrecord.ClassifyRead(readErr)
	}
	if err := inventoryrecord.Validate(winner, rootID); err != nil {
		return inventoryOutcome{}, wrecord.Refuse(tx, err)
	}
	outcome := inventoryOutcome{winner: winner, verdict: inventoryTaskVerdict(winner, taskID, workspaceID, requestSHA256, requireWorkspaceMatch)}
	if outcome.verdict != inventoryMatches {
		return outcome, nil
	}
	return outcome, tx.Verify(name, winner)
}

// inventoryTaskVerdict compares a task's inventory winner with the request
// that wants it.
func inventoryTaskVerdict(winner inventoryrecord.Record, taskID, workspaceID, requestSHA256 string, requireWorkspaceMatch bool) inventoryVerdict {
	switch {
	case winner.TaskID != taskID:
		return inventoryIdentityMismatch
	case requireWorkspaceMatch && winner.WorkspaceID != workspaceID:
		return inventoryIdentityMismatch
	case winner.RequestSHA256 == requestSHA256:
		return inventoryMatches
	case winner.WorkspaceID != workspaceID:
		return inventoryIdentityMismatch
	default:
		return inventoryDifferentRequest
	}
}

func inventoryMatchesRequest(record inventoryrecord.Record, request registrationcontract.ResourceRequest) bool {
	return record.SchemaVersion == task.SchemaVersion && record.RootID == request.RootID && record.WorkspaceID == request.WorkspaceID && record.TaskID == request.TaskID && record.RequestSHA256 == request.RequestSHA256
}

func readCanonicalWorkspaceInventoryTx(tx *taskdir.ControlTransaction, workspaceID, rootID string) (workspace inventoryrecord.Record, resultErr error) {
	workspace, resultErr = inventoryrecord.ReadTx(tx, WorkspaceName(workspaceID), rootID)
	if resultErr != nil {
		return workspace, resultErr
	}
	if workspace.WorkspaceID != workspaceID {
		return workspace, tx.Refuse(errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch))
	}
	initial, resultErr := inventoryrecord.ReadTx(tx, TaskName(workspace.TaskID), rootID)
	if resultErr != nil {
		return workspace, resultErr
	}
	if initial != workspace {
		return workspace, tx.Refuse(errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch))
	}
	return workspace, nil
}

// Validate compares the handle's request to its original registry pair.
// The caller's reading selects whether the match can authorize further work.
func Validate(ctx context.Context, store *taskdir.Store, request registrationcontract.ResourceRequest, reading taskdir.ControlReading) (resultErr error) {
	registry, err := store.OpenWorkspaceRegistry(ctx, false)
	if err != nil {
		if task.RecordAbsent(err) {
			return prooferr.Classify(task.ErrEvidenceFault, err)
		}
		return wrecord.ClassifyRead(err)
	}
	// Match the existing canonical registry reader's terminal Close contract.
	// A cleanup fault refuses the gate and names its exact unresolved resource;
	// ControlDir.Close is sticky, so this does not promise an unavailable retry.
	defer func() {
		if closeErr := registry.Close(); closeErr != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("close existing workspace registry %s: %w", filepath.Join(store.Root, "workspace-registry"), closeErr))
		}
	}()
	return registry.ReadWithLock(ctx, reading, func(tx *taskdir.ControlTransaction) error { return validateResourceInventoryTx(tx, request) })
}

// validateResourceInventoryTx reuses the inventory owner's canonical pairing
// and request comparison. It reads/verifies existing records, never repairs them.
func validateResourceInventoryTx(tx *taskdir.ControlTransaction, request registrationcontract.ResourceRequest) error {
	winner, err := readCanonicalWorkspaceInventoryTx(tx, request.WorkspaceID, request.RootID)
	if err != nil {
		return err
	}
	if !inventoryMatchesRequest(winner, request) {
		return tx.Refuse(errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch))
	}
	return nil
}

// IDs returns the sorted workspace IDs only after verifying the full registry pairing.
func IDs(ctx context.Context, store *taskdir.Store) (ids []string, resultErr error) {
	registry, err := store.OpenWorkspaceRegistry(ctx, false)
	if task.RecordAbsent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, registry.Close()) }()

	ids, err = taskdir.ControlValue(func(fn func(*taskdir.ControlTransaction) error) error {
		return reportRegistry(ctx, registry, fn)
	}, func(tx *taskdir.ControlTransaction) ([]string, error) {
		tasks, workspaces, readErr := readResourceInventory(tx, store.RootID)
		if readErr != nil {
			return nil, readErr
		}
		if pairingErr := validateResourceInventoryPairing(tasks, workspaces); pairingErr != nil {
			return nil, pairingErr
		}
		return slices.Collect(maps.Keys(workspaces)), nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(ids)
	return ids, nil
}

func readResourceInventory(tx *taskdir.ControlTransaction, rootID string) (tasks, workspaces map[string]inventoryrecord.Record, resultErr error) {
	names, err := tx.RecordNames()
	if err != nil {
		return nil, nil, err
	}
	tasks = make(map[string]inventoryrecord.Record)
	workspaces = make(map[string]inventoryrecord.Record)
	for _, name := range names {
		record, id, workspaceEntry, candidate, readErr := readInventoryEntry(tx, name, rootID)
		if readErr != nil {
			return nil, nil, readErr
		}
		if !candidate {
			continue
		}
		if workspaceEntry {
			workspaces[id] = record
		} else {
			tasks[id] = record
		}
	}
	return tasks, workspaces, nil
}

func readInventoryEntry(tx *taskdir.ControlTransaction, name, rootID string) (record inventoryrecord.Record, id string, workspaceEntry, candidate bool, resultErr error) {
	workspaceID, workspaceCandidate, workspaceErr := parseWorkspaceInventoryName(name)
	taskID, taskCandidate, taskErr := parseTaskInventoryName(name)
	if workspaceErr != nil {
		return record, "", false, false, tx.Refuse(workspaceErr)
	}
	if taskErr != nil {
		return record, "", false, false, tx.Refuse(taskErr)
	}
	if workspaceCandidate && taskCandidate {
		return record, "", false, false, tx.Refuse(task.ErrEvidenceFault)
	}
	if !workspaceCandidate && !taskCandidate {
		return record, "", false, false, nil
	}
	var readErr error
	record, readErr = inventoryrecord.ReadTx(tx, name, rootID)
	if readErr != nil {
		return record, "", false, false, readErr
	}
	if workspaceCandidate {
		if record.WorkspaceID != workspaceID {
			return record, "", false, false, tx.Refuse(errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch))
		}
		return record, workspaceID, true, true, nil
	}
	if record.TaskID != taskID {
		return record, "", false, false, tx.Refuse(errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch))
	}
	return record, taskID, false, true, nil
}

func validateResourceInventoryPairing(tasks, workspaces map[string]inventoryrecord.Record) error {
	for _, record := range workspaces {
		taskRecord, matched := tasks[record.TaskID]
		if !matched || taskRecord != record {
			return errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch)
		}
	}
	for _, record := range tasks {
		workspaceRecord, matched := workspaces[record.WorkspaceID]
		if !matched {
			return errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch)
		}
		if record.TaskID == workspaceRecord.TaskID && workspaceRecord != record {
			return errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch)
		}
	}
	return nil
}

// TaskName identifies a task in the workspace registry.
func TaskName(id string) string { return "task-" + id + ".json" }

// WorkspaceName identifies a workspace in the registry.
func WorkspaceName(id string) string { return "workspace-" + id + ".json" }

func parseWorkspaceInventoryName(name string) (string, bool, error) {
	return recordname.ParseIDName(name, "workspace-", ".json")
}

func parseTaskInventoryName(name string) (string, bool, error) {
	return recordname.ParseIDName(name, "task-", ".json")
}
