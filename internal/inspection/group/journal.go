// Package group owns inspection group creation, generation migration and
// observation of the supervisor's single-slot inspection queue.
package group

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/inspection/group/internal/edgerecord"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/inspection/internal/controlwrite"
	"github.com/hishamkaram/delegation-layer/internal/inspection/internal/permit"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

const (
	groupRequestRecordName     = "request.json"
	groupCreationRecordName    = "creation.json"
	groupObservationRecordName = "observation.json"
	groupMigrationRecordName   = "migration.json"
	groupMigrationDoneName     = "migration-complete.json"
)

// GroupJournal owns the root-scoped inspection-group control directory.
// Records are outside ordinary task directories and contain no task payloads.
type GroupJournal struct {
	control    *taskdir.ControlDir
	request    grouprecord.GroupRequestRecord
	requestSHA string
}

// GroupPermit authorizes exactly one already-recorded group creation attempt.
// It cannot authorize a task submission, worker start, or any other command.
type GroupPermit struct {
	state      *permit.OneShot
	rootID     string
	supervisor supervisorref.SupervisorRef
}

// ConsumeInspectionGroup marks the group-creation permit consumed before an
// external supervisor mutation. Its name is action-specific so this permit
// cannot satisfy pueue's submission or stop interface.
func (p *GroupPermit) ConsumeInspectionGroup() error {
	if p == nil {
		return task.ErrInvalidPermit
	}
	return p.state.Use()
}

// InspectionGroupRootID returns the root identity saved in the group request.
func (p *GroupPermit) InspectionGroupRootID() string {
	if p == nil {
		return ""
	}
	return p.rootID
}

// InspectionGroupSupervisor returns the supervisor binding saved in the group
// request. The value is returned by copy.
func (p *GroupPermit) InspectionGroupSupervisor() supervisorref.SupervisorRef {
	if p == nil {
		return supervisorref.SupervisorRef{}
	}
	return p.supervisor
}

// Consume retains the journal-level one-shot API for callers that consume a
// group permit directly. The pueue boundary uses ConsumeInspectionGroup.
func (p *GroupPermit) Consume() error {
	return p.ConsumeInspectionGroup()
}

// OpenGroup opens the root-scoped inspection group journal after validating
// the complete fresh supervisor binding. The journal retains the original
// installation provenance while replay is bound to the logical supervisor
// config and endpoint. Static validation happens before the journal directory
// is opened or created.
func OpenGroup(store *taskdir.Store, binding supervisorref.SupervisorRef) (journal *GroupJournal, resultErr error) {
	return OpenGroupContext(context.Background(), store, binding)
}

// OpenGroupContext opens the root-scoped inspection group while preserving the
// caller's bounded admission context.
func OpenGroupContext(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef) (*GroupJournal, error) {
	if ctx == nil {
		return nil, errors.New("nil inspection context")
	}
	return openGroup(ctx, store, binding)
}

// OpenGroupGeneration opens the exact supervisor generation recorded by the
// binding without consulting or changing the root migration head. Historical
// continuations use this path after a successor generation has been published;
// they must keep using their recorded journal generation.
func OpenGroupGeneration(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef) (*GroupJournal, error) {
	if ctx == nil {
		return nil, errors.New("nil inspection context")
	}
	expected, err := expectedGroupRequest(store, binding)
	if err != nil {
		return nil, err
	}
	return openGroupGeneration(ctx, store, binding, expected)
}

// OpenGroupHistorical reopens the exact journal generation recorded by a
// continuation. The initial generation is the root journal, including after
// later migrations; only a published successor uses a generation directory.
func OpenGroupHistorical(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef) (*GroupJournal, error) {
	if ctx == nil {
		return nil, errors.New("nil inspection context")
	}
	root, err := ReadGroupRequest(ctx, store)
	if task.RecordAbsent(err) {
		return nil, fmt.Errorf("%w: inspection group root journal is missing", task.ErrEvidenceFault)
	}
	if err != nil {
		return nil, err
	}
	if supervisorref.SameSupervisorIdentity(root.Supervisor, binding) {
		return OpenGroupContext(ctx, store, binding)
	}
	expected, err := expectedGroupRequest(store, binding)
	if err != nil {
		return nil, err
	}
	_, published, err := readMigrationChain(ctx, store, root, &expected)
	if err != nil {
		return nil, err
	}
	if !published {
		return nil, fmt.Errorf("%w: historical inspection supervisor is not a published generation", task.ErrEvidenceFault)
	}
	return openExistingGroupGeneration(ctx, store, expected)
}

// proveRootGroupRequest makes the root journal's request durable for a caller
// that acts on an unmigrated head. No edge and no successor journal stands
// witness for it, so each acting read issues the one barrier of the root
// journal.
func proveRootGroupRequest(ctx context.Context, store *taskdir.Store, head grouprecord.GroupRequestRecord) (resultErr error) {
	control, err := store.OpenInspectionGroupContext(ctx, false)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, control.Close()) }()
	return control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		return tx.Verify(groupRequestRecordName, head)
	})
}

// proveGroupHead proves the records a head already read rests on: the root
// request of an unmigrated head, or the completed edges behind a migrated one.
func proveGroupHead(ctx context.Context, store *taskdir.Store, head grouprecord.GroupRequestRecord, migrated bool) error {
	if !migrated {
		return proveRootGroupRequest(ctx, store, head)
	}
	_, _, err := proveGenerationPublication(ctx, store, head)
	return err
}

// openExistingGroupGeneration reopens a published generation for a recorded
// continuation. A completed migration marker is the durable publication point
// for the generation, so its journal is materialized on replay if a crash
// happened after the marker was synced but before the journal was written.
func openExistingGroupGeneration(ctx context.Context, store *taskdir.Store, expected grouprecord.GroupRequestRecord) (*GroupJournal, error) {
	return openGroupGenerationJournal(ctx, store, expected, func(existing grouprecord.GroupRequestRecord) error {
		if !grouprecord.SameGroupRequest(existing, expected) {
			return fmt.Errorf("%w: retained inspection generation does not match binding", task.ErrEvidenceFault)
		}
		return nil
	})
}

func openGroupGenerationJournal(ctx context.Context, store *taskdir.Store, expected grouprecord.GroupRequestRecord, accept func(grouprecord.GroupRequestRecord) error) (*GroupJournal, error) {
	control, request, err := openGenerationJournal(ctx, store, expected, accept)
	if err != nil {
		return nil, err
	}
	return &GroupJournal{control: control, request: request, requestSHA: edgerecord.Digest(request)}, nil
}

// ReadGroupRequest returns the immutable legacy group binding without creating
// a journal or contacting the supervisor.
func ReadGroupRequest(ctx context.Context, store *taskdir.Store) (record grouprecord.GroupRequestRecord, resultErr error) {
	if store == nil {
		return grouprecord.GroupRequestRecord{}, errors.New("nil inspection store")
	}
	control, err := store.OpenInspectionGroupContext(ctx, false)
	if err != nil {
		return grouprecord.GroupRequestRecord{}, err
	}
	defer func() { resultErr = errors.Join(resultErr, control.Close()) }()
	record, err = readGroupRequest(ctx, control)
	if task.RecordAbsent(err) {
		return grouprecord.GroupRequestRecord{}, fmt.Errorf("%w: inspection group request is missing", task.ErrEvidenceFault)
	}
	return record, err
}

func openGroup(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef) (journal *GroupJournal, resultErr error) {
	expected, err := expectedGroupRequest(store, binding)
	if err != nil {
		return nil, err
	}
	control, err := store.OpenInspectionGroupContext(ctx, true)
	if err != nil {
		return nil, err
	}
	return openGroupControl(ctx, control, store.RootID, binding, expected)
}

func openGroupGeneration(ctx context.Context, store *taskdir.Store, binding supervisorref.SupervisorRef, expected grouprecord.GroupRequestRecord) (*GroupJournal, error) {
	return openGroupGenerationJournal(ctx, store, expected, func(existing grouprecord.GroupRequestRecord) error {
		return validateExistingGroupRequest(store.RootID, binding, expected, existing)
	})
}

func expectedGroupRequest(store *taskdir.Store, binding supervisorref.SupervisorRef) (grouprecord.GroupRequestRecord, error) {
	if store == nil {
		return grouprecord.GroupRequestRecord{}, errors.New("nil inspection store")
	}
	if rootErr := recordid.ValidateRootID(store.RootID); rootErr != nil {
		return grouprecord.GroupRequestRecord{}, rootErr
	}
	if bindingErr := supervisorref.ValidateFreshSupervisorRef(binding); bindingErr != nil {
		return grouprecord.GroupRequestRecord{}, bindingErr
	}
	expected := grouprecord.GroupRequestRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        store.RootID,
		Supervisor:    binding,
		Name:          contract.GroupForRoot(store.RootID),
		ParallelTasks: 1,
	}
	if requestErr := grouprecord.ValidateGroupRequest(expected, store.RootID, binding); requestErr != nil {
		return grouprecord.GroupRequestRecord{}, prooferr.Classify(task.ErrInvariantFault, fmt.Errorf("constructed group request: %w", requestErr))
	}
	return expected, nil
}

func openGroupControl(ctx context.Context, control *taskdir.ControlDir, rootID string, binding supervisorref.SupervisorRef, expected grouprecord.GroupRequestRecord) (journal *GroupJournal, resultErr error) {
	if control == nil {
		return nil, errors.New("nil inspection group control")
	}
	closeOnError := true
	defer func() {
		if closeOnError {
			resultErr = errors.Join(resultErr, control.Close())
		}
	}()

	winner, establishErr := establishGroupRequest(ctx, control, rootID, binding, expected)
	if establishErr != nil {
		return nil, establishErr
	}
	requestBytes, err := controlrecord.MarshalCanonical(winner)
	if err != nil {
		return nil, err
	}
	requestSHA := taskdigest.ComputeSHA256(requestBytes)

	journal = &GroupJournal{control: control, request: winner, requestSHA: requestSHA}
	closeOnError = false
	return journal, nil
}

// readGroupRequest reports a journal's request. A caller that acts on it
// verifies it in the transaction it acts under.
func readGroupRequest(ctx context.Context, control *taskdir.ControlDir) (record grouprecord.GroupRequestRecord, resultErr error) {
	if control == nil {
		return grouprecord.GroupRequestRecord{}, os.ErrClosed
	}
	resultErr = reportGroupRecords(ctx, control, func(tx *taskdir.ControlTransaction) error {
		return tx.Read(groupRequestRecordName, &record)
	})
	return record, resultErr
}

func establishGroupRequest(ctx context.Context, control *taskdir.ControlDir, rootID string, binding supervisorref.SupervisorRef, expected grouprecord.GroupRequestRecord) (grouprecord.GroupRequestRecord, error) {
	return taskdir.ControlValue(controlwrite.Bind(ctx, control), func(tx *taskdir.ControlTransaction) (grouprecord.GroupRequestRecord, error) {
		var existing grouprecord.GroupRequestRecord
		readErr := tx.Read(groupRequestRecordName, &existing)
		if readErr == nil {
			if err := validateExistingGroupRequest(rootID, binding, expected, existing); err != nil {
				return grouprecord.GroupRequestRecord{}, tx.Refuse(err)
			}
			// The rooted winner was read in this transaction, which proves it
			// before returning. It is never rewritten: its original launch
			// provenance stays.
			return existing, nil
		}
		if !task.RecordAbsent(readErr) {
			return grouprecord.GroupRequestRecord{}, readErr
		}
		return createGroupRequest(tx, rootID, binding, expected)
	})
}

func validateExistingGroupRequest(rootID string, binding supervisorref.SupervisorRef, expected, existing grouprecord.GroupRequestRecord) error {
	if validateErr := grouprecord.ValidateGroupRequest(existing, rootID, binding); validateErr != nil {
		return prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("invalid group request: %w", validateErr))
	}
	if !grouprecord.SameGroupRequest(existing, expected) {
		return fmt.Errorf("%w: group binding changed", task.ErrEvidenceFault)
	}
	return nil
}

func createGroupRequest(tx *taskdir.ControlTransaction, rootID string, binding supervisorref.SupervisorRef, expected grouprecord.GroupRequestRecord) (grouprecord.GroupRequestRecord, error) {
	created, putErr := tx.Put(groupRequestRecordName, expected)
	if putErr != nil {
		return grouprecord.GroupRequestRecord{}, putErr
	}
	if created {
		return expected, nil
	}

	// The control lock normally makes this path unreachable, but a preexisting
	// winner must still be validated before acceptance.
	var winner grouprecord.GroupRequestRecord
	if winnerReadErr := tx.Read(groupRequestRecordName, &winner); winnerReadErr != nil {
		return grouprecord.GroupRequestRecord{}, winnerReadErr
	}
	if validateErr := grouprecord.ValidateGroupRequest(winner, rootID, binding); validateErr != nil {
		return grouprecord.GroupRequestRecord{}, tx.Refuse(prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("invalid group request winner: %w", validateErr)))
	}
	if !grouprecord.SameGroupRequest(winner, expected) {
		return grouprecord.GroupRequestRecord{}, tx.Refuse(fmt.Errorf("%w: group binding changed", task.ErrEvidenceFault))
	}
	return winner, nil
}

// ClaimCreate records a durable create-once intent. Replays never yield a new
// permit, even when the existing guard bytes are identical.
func (g *GroupJournal) ClaimCreate(now time.Time) (*GroupPermit, error) {
	return g.ClaimCreateContext(context.Background(), now)
}

// ClaimCreateContext records the create-once intent within the caller's
// admission lifetime. A canceled or expired caller cannot publish a guard
// that would prevent a later, still-authorized reconciliation.
func (g *GroupJournal) ClaimCreateContext(ctx context.Context, now time.Time) (*GroupPermit, error) {
	if g == nil || g.control == nil {
		return nil, os.ErrClosed
	}
	created, err := taskdir.ControlValue(controlwrite.Bind(ctx, g.control), func(tx *taskdir.ControlTransaction) (bool, error) {
		var existing grouprecord.GroupCreationRecord
		readErr := tx.Read(groupCreationRecordName, &existing)
		if readErr == nil {
			if validateErr := grouprecord.ValidateGroupCreation(existing, g.requestSHA); validateErr != nil {
				return false, prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("invalid persisted group creation: %w", validateErr))
			}
			// The first claim may have linked this guard before a failed
			// barrier. The transaction proves this read before it returns,
			// so a replay is reported only over a proven guard.
			return false, nil
		}
		if !task.RecordAbsent(readErr) {
			return false, groupClaimReadError(readErr)
		}

		createdAt, timeErr := grouprecord.ValidGroupTime(now)
		if timeErr != nil {
			return false, timeErr
		}
		record := grouprecord.GroupCreationRecord{
			SchemaVersion: task.SchemaVersion,
			RequestSHA256: g.requestSHA,
			CreatedAt:     createdAt,
		}
		if validateErr := grouprecord.ValidateGroupCreation(record, g.requestSHA); validateErr != nil {
			return false, validateErr
		}
		return tx.Put(groupCreationRecordName, record)
	})
	if err != nil {
		return nil, err
	}
	if !created {
		return nil, task.ErrAlreadySubmitted
	}
	return &GroupPermit{state: new(permit.OneShot), rootID: g.request.RootID, supervisor: g.request.Supervisor}, nil
}

func groupClaimReadError(readErr error) error {
	var pathErr *os.PathError
	if errors.As(readErr, &pathErr) || errors.Is(readErr, os.ErrClosed) {
		return readErr
	}
	return prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("invalid persisted group creation: %w", readErr))
}

// Observe validates a fresh supervisor snapshot and durably records its
// bounded positive facts. Existing observation bytes are never trusted in
// place of the supplied snapshot.
func (g *GroupJournal) Observe(snapshot queuestatus.QueueSnapshot) error {
	return g.ObserveContext(context.Background(), snapshot)
}

// ObserveContext is the context-aware form of Observe used by bounded
// admission paths.
func (g *GroupJournal) ObserveContext(ctx context.Context, snapshot queuestatus.QueueSnapshot) error {
	if g == nil || g.control == nil {
		return os.ErrClosed
	}
	if ctx == nil {
		return errors.New("nil observation context")
	}
	record, err := grouprecord.GroupObservationForSnapshot(g.request, g.requestSHA, snapshot)
	if err != nil {
		return err
	}
	return controlwrite.Run(ctx, g.control, func(tx *taskdir.ControlTransaction) error {
		_, putErr := tx.Put(groupObservationRecordName, record)
		return putErr
	})
}

// Name returns the immutable supervisor group name derived from the root ID.
func (g *GroupJournal) Name() string {
	if g == nil {
		return ""
	}
	return g.request.Name
}

// Digest returns the canonical request.json digest used by all group records.
func (g *GroupJournal) Digest() string {
	if g == nil {
		return ""
	}
	return g.requestSHA
}

// Request returns the immutable group request value.
func (g *GroupJournal) Request() grouprecord.GroupRequestRecord {
	if g == nil {
		return grouprecord.GroupRequestRecord{}
	}
	return g.request
}

// Close releases the group journal handle.
func (g *GroupJournal) Close() error {
	if g == nil || g.control == nil {
		return nil
	}
	return g.control.Close()
}

var _ pueue.InspectionGroupPermit = (*GroupPermit)(nil)
