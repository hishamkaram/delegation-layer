package group

import (
	"context"
	"errors"
	"fmt"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/inspection/group/internal/edgerecord"

	"github.com/hishamkaram/delegation-layer/internal/inspection/internal/controlwrite"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// groupChainProofName is the chain proof memo of a successor generation
// journal. The version is part of the name, and the name stays outside the
// "migration" family that proposal enumeration reads.
const groupChainProofName = "chain-proven-v1.json"

// migrationEdge is one completed edge and the generation whose journal holds
// it.
type migrationEdge struct {
	source grouprecord.GroupRequestRecord
	record grouprecord.GroupMigrationRecord
}

// readMigrationChain reports the completed edges from root. With a target it
// stops at the first generation that is the target's logical request and
// says whether it reached one; without a target it follows the chain to its
// head. It is a report: it issues no barrier and authorizes nothing.
func readMigrationChain(ctx context.Context, store *taskdir.Store, root grouprecord.GroupRequestRecord, target *grouprecord.GroupRequestRecord) (edges []migrationEdge, reached bool, resultErr error) {
	current := root
	seen := map[string]struct{}{edgerecord.Digest(current): {}}
	for {
		if target != nil && grouprecord.SameGroupRequest(current, *target) {
			return edges, true, nil
		}
		record, found, err := readMigrationRecord(ctx, store, current, groupMigrationDoneName)
		if err != nil {
			return nil, false, err
		}
		if !found {
			return edges, target == nil, nil
		}
		if err := edgerecord.Validate(record, store.RootID, current); err != nil {
			return nil, false, prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("invalid group migration chain: %w", err))
		}
		digest := edgerecord.Digest(record.Successor)
		if _, exists := seen[digest]; exists {
			return nil, false, fmt.Errorf("%w: cyclic group migration chain", task.ErrEvidenceFault)
		}
		seen[digest] = struct{}{}
		edges = append(edges, migrationEdge{source: current, record: record})
		current = record.Successor
	}
}

// chainProofFor builds the memo that witnesses edges, without the stored
// request digest: that is known only under the successor journal's lease.
func chainProofFor(rootID string, root grouprecord.GroupRequestRecord, edges []migrationEdge) (grouprecord.GroupChainProofRecord, error) {
	digests := make([]string, 0, len(edges)+1)
	digests = append(digests, edgerecord.Digest(root))
	for _, edge := range edges {
		digests = append(digests, edge.record.SuccessorSHA256)
	}
	chain, err := grouprecord.GroupChainDigest(digests)
	if err != nil {
		return grouprecord.GroupChainProofRecord{}, err
	}
	return grouprecord.GroupChainProofRecord{
		SchemaVersion: task.SchemaVersion, RootID: rootID, RootRequestSHA256: digests[0], ChainSHA256: chain,
	}, nil
}

// generationChainProven reports whether target's own journal holds the memo
// for exactly this chain and its stored request. The memo is linked only
// after the chain's edges and that request were proven, so reading it needs
// no barrier. A journal without the memo, or holding another request, is not
// a witness. A memo that names another chain or request is an evidence fault.
func generationChainProven(ctx context.Context, store *taskdir.Store, target grouprecord.GroupRequestRecord, want grouprecord.GroupChainProofRecord) (proven bool, resultErr error) {
	control, err := store.OpenInspectionGroupGenerationContext(ctx, grouprecord.GroupGeneration(target.Supervisor), false)
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { resultErr = errors.Join(resultErr, control.Close()) }()
	var request grouprecord.GroupRequestRecord
	var memo grouprecord.GroupChainProofRecord
	err = reportGroupRecords(ctx, control, func(tx *taskdir.ControlTransaction) error {
		if readErr := tx.Read(groupRequestRecordName, &request); readErr != nil {
			return readErr
		}
		return tx.Read(groupChainProofName, &memo)
	})
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !grouprecord.SameGroupRequest(request, target) {
		return false, nil
	}
	want.RequestSHA256 = edgerecord.Digest(request)
	if memo != want {
		return false, fmt.Errorf("%w: inspection chain proof memo does not match its chain and request", task.ErrEvidenceFault)
	}
	return true, nil
}

// proveGenerationPublication runs before a successor generation journal is
// written and before a caller acts on a migrated head. A completed migration
// edge publishes the generation it names and is visible before it is
// durable, so a journal created or an effect taken from an edge a crash could
// still remove would be left with no chain leading to it. A successor that
// no completed chain from the root reaches is refused. A successor whose
// journal holds the matching chain proof memo was proven before and costs no
// barrier: witnessed is true. Otherwise every completed edge of the chain is
// proven in its own journal and the memo to publish behind the successor's
// request is returned.
func proveGenerationPublication(ctx context.Context, store *taskdir.Store, successor grouprecord.GroupRequestRecord) (memo grouprecord.GroupChainProofRecord, witnessed bool, resultErr error) {
	root, err := ReadGroupRequest(ctx, store)
	if err != nil {
		if task.RecordAbsent(err) {
			return memo, false, fmt.Errorf("%w: inspection generation has no root journal to publish it", task.ErrEvidenceFault)
		}
		return memo, false, err
	}
	edges, published, err := readMigrationChain(ctx, store, root, &successor)
	if err != nil {
		return memo, false, err
	}
	if !published || len(edges) == 0 {
		return memo, false, fmt.Errorf("%w: inspection generation is not published by a completed migration", task.ErrEvidenceFault)
	}
	memo, err = chainProofFor(store.RootID, root, edges)
	if err != nil {
		return memo, false, err
	}
	witnessed, err = generationChainProven(ctx, store, successor, memo)
	if err != nil || witnessed {
		return memo, witnessed, err
	}
	for _, edge := range edges {
		if err = proveMigrationEdge(ctx, store, edge.source, edge.record); err != nil {
			return memo, false, err
		}
	}
	return memo, false, nil
}

// proveMigrationEdge makes one completed edge durable in the journal of the
// generation it leaves. The transaction checks the exact record the walk read
// and issues the one barrier of that journal before it returns.
func proveMigrationEdge(ctx context.Context, store *taskdir.Store, source grouprecord.GroupRequestRecord, edge grouprecord.GroupMigrationRecord) (resultErr error) {
	control, err := openMigrationControl(ctx, store, source, false)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, control.Close()) }()
	return control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		return tx.Verify(groupMigrationDoneName, edge)
	})
}

// openGenerationJournal opens target's generation journal for a caller that
// acts through it. A witnessed journal is opened as it is. Any other is
// materialized: its chain was just proven, so under one lease its request is
// established or verified and the chain proof memo is linked behind it.
// accept checks a request the journal already holds.
func openGenerationJournal(ctx context.Context, store *taskdir.Store, target grouprecord.GroupRequestRecord, accept func(grouprecord.GroupRequestRecord) error) (control *taskdir.ControlDir, request grouprecord.GroupRequestRecord, resultErr error) {
	memo, witnessed, err := proveGenerationPublication(ctx, store, target)
	if err != nil {
		return nil, request, err
	}
	// The memo's journal exists, so a witnessed open creates nothing.
	control, err = store.OpenInspectionGroupGenerationContext(ctx, grouprecord.GroupGeneration(target.Supervisor), !witnessed)
	if err != nil {
		return nil, request, err
	}
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, control.Close())
			control = nil
		}
	}()
	if witnessed {
		if request, err = readGroupRequest(ctx, control); err != nil {
			return control, request, err
		}
		return control, request, accept(request)
	}
	request, err = taskdir.ControlValue(controlwrite.Bind(ctx, control), func(tx *taskdir.ControlTransaction) (grouprecord.GroupRequestRecord, error) {
		established, establishErr := establishGenerationRequest(tx, target, accept)
		if establishErr != nil {
			return grouprecord.GroupRequestRecord{}, establishErr
		}
		proof := memo
		proof.RequestSHA256 = edgerecord.Digest(established)
		// Put proves the request first, and accepts only this exact memo.
		if _, putErr := tx.Put(groupChainProofName, proof); putErr != nil {
			return grouprecord.GroupRequestRecord{}, putErr
		}
		return established, nil
	})
	return control, request, err
}

// establishGenerationRequest accepts the request a generation journal holds
// or creates the target's.
func establishGenerationRequest(tx *taskdir.ControlTransaction, target grouprecord.GroupRequestRecord, accept func(grouprecord.GroupRequestRecord) error) (grouprecord.GroupRequestRecord, error) {
	var existing grouprecord.GroupRequestRecord
	err := tx.Read(groupRequestRecordName, &existing)
	if err == nil {
		if acceptErr := accept(existing); acceptErr != nil {
			return grouprecord.GroupRequestRecord{}, tx.Refuse(acceptErr)
		}
		// Read in this transaction, so proven before the memo is linked.
		return existing, nil
	}
	if !task.RecordAbsent(err) {
		return grouprecord.GroupRequestRecord{}, err
	}
	created, err := tx.Put(groupRequestRecordName, target)
	if err != nil {
		return grouprecord.GroupRequestRecord{}, err
	}
	if !created {
		return grouprecord.GroupRequestRecord{}, tx.Refuse(fmt.Errorf("%w: group request changed during materialization", task.ErrEvidenceFault))
	}
	return target, nil
}

// migratedHeadWitnessed reports whether head's journal holds the chain proof
// memo for the chain that currently leads to it. It proves and writes
// nothing.
func migratedHeadWitnessed(ctx context.Context, store *taskdir.Store, head grouprecord.GroupRequestRecord) (bool, error) {
	root, err := ReadGroupRequest(ctx, store)
	if err != nil {
		return false, err
	}
	edges, reached, err := readMigrationChain(ctx, store, root, &head)
	if err != nil || !reached || len(edges) == 0 {
		return false, err
	}
	want, err := chainProofFor(store.RootID, root, edges)
	if err != nil {
		return false, err
	}
	return generationChainProven(ctx, store, head, want)
}
