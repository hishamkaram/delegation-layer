package taskdir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/dirscan"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prepared"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/namespacerefusal"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/stagename"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/strayfile"
)

// PartialFenceSelection names the immutable evidence or explicit operator
// authority for one partial-recovery attempt. A supplied digest always guards
// the actual task.json bytes, independently of attribution.
type PartialFenceSelection struct {
	Frozen               *RecordedTaskIdentity
	OperatorUnattributed bool
	ExpectedSpecSHA256   string
}

// FencePartialTaskContext is explicit recovery only. A nil frozen request is
// permitted solely with local operator authorization, never a generic scan.
// Lock order: maintenance -> mutation -> admission -> lifetime -> run -> nonblocking namespace.
func (s *Store) FencePartialTaskContext(ctx context.Context, id string, selection PartialFenceSelection) (result namespacerefusal.NamespaceResolution, resultErr error) {
	defer func() {
		if resultErr != nil {
			result = namespacerefusal.NamespaceResolution{Resolution: "unresolved"}
		}
	}()
	if err := s.validatePartialFenceRequest(id, selection); err != nil {
		return result, err
	}
	if err := s.RequireConnectorEnabled(ctx); err != nil {
		return result, err
	}
	ancestors, err := s.beginConnectorMutationContext(ctx, false)
	if err != nil {
		return result, err
	}
	defer s.finishConnectorAncestors(&resultErr, ancestors)
	exists, err := s.TaskEntryExists(id)
	if err != nil {
		return result, err
	}
	if !exists {
		if selection.ExpectedSpecSHA256 != "" {
			return result, fmt.Errorf("%w: expected spec requires recorded task bytes", task.ErrEvidenceFault)
		}
		return namespacerefusal.NamespaceResolution{Resolution: "unresolved"}, nil
	}
	td, err := s.newTaskHandle(id, true)
	if err != nil {
		return result, err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	return td.withPartialFenceExclusionContext(ctx, func() (namespacerefusal.NamespaceResolution, error) {
		return td.fencePartialPreparationContext(ctx, selection)
	})
}

// fencePartialPreparationContext runs only under maintenance, admission,
// lifetime and run exclusion. It owns the final namespace proof and commit.
func (td *TaskDir) fencePartialPreparationContext(ctx context.Context, selection PartialFenceSelection) (result namespacerefusal.NamespaceResolution, resultErr error) {
	namespace, err := td.store.taskNamespaceContext(ctx, td.TaskID)
	if err != nil {
		return result, err
	}
	defer func() { resultErr = errors.Join(resultErr, td.store.closeNamespace(namespace)) }()
	if _, err = td.store.PinRootContext(ctx); err != nil {
		return result, err
	}
	current, err := td.recordedTaskIdentityContext(ctx)
	if err != nil && !task.RecordAbsent(err) {
		return result, td.ProvePreparedRefusal(err)
	}
	if err = selection.matchIdentity(current); err != nil {
		if current != nil {
			err = td.ProvePreparedRefusal(err)
		}
		return result, err
	}
	completeErr := td.preparedIdentityCompleteContext(ctx, current)
	if completeErr != nil {
		if !task.RecordAbsent(completeErr) {
			return result, td.ProvePreparedRefusal(completeErr)
		}
		if err = td.provePreparationOnlyContext(ctx, current, true); err != nil {
			return result, td.ProvePreparedRefusal(err)
		}
	}
	// Both a final "existing" selection and a refusal in another directory
	// depend on the task records checked under exclusion.
	if err = td.ProvePreparedRead(nil); err != nil {
		return result, err
	}
	if completeErr == nil || selection.mustPreserveAttribution(current) {
		return namespacerefusal.NamespaceResolution{Resolution: "existing"}, nil
	}
	frozen := selection.Frozen
	candidate := namespacerefusal.NamespaceRefusal{SchemaVersion: task.SchemaVersion, RootID: td.store.RootID, TaskID: td.TaskID, Unattributed: frozen == nil}
	if frozen != nil {
		candidate.Origin = frozen.request.Origin.Clone()
	}
	return td.store.commitNamespaceRefusalContext(ctx, candidate)
}

// Connector validation requires a binding for every recorded origin.
// An operator fence cannot erase that origin.
func (selection PartialFenceSelection) mustPreserveAttribution(current *RecordedTaskIdentity) bool {
	return selection.OperatorUnattributed && current != nil && current.request.Origin != nil
}

// matchIdentity applies every supplied guard to the same recorded bytes.
func (selection PartialFenceSelection) matchIdentity(current *RecordedTaskIdentity) error {
	if selection.ExpectedSpecSHA256 != "" {
		if current == nil {
			return fmt.Errorf("%w: expected spec requires recorded task bytes", task.ErrEvidenceFault)
		}
		if taskdigest.ComputeSHA256(current.data) != selection.ExpectedSpecSHA256 {
			return task.ErrRequestConflict
		}
	}
	if selection.Frozen != nil && (current == nil || !bytes.Equal(current.data, selection.Frozen.data)) {
		return task.ErrRequestConflict
	}
	return nil
}

func (s *Store) validatePartialFenceRequest(id string, selection PartialFenceSelection) error {
	if err := recordid.ValidateTaskID(id); err != nil {
		return err
	}
	if selection.ExpectedSpecSHA256 != "" {
		if err := taskdigest.ValidateSHA256(selection.ExpectedSpecSHA256); err != nil {
			return err
		}
	}
	frozen := selection.Frozen
	if (frozen == nil && !selection.OperatorUnattributed) || (frozen != nil && selection.OperatorUnattributed) {
		return errors.New("partial refusal requires exactly one frozen request or explicit local operator selection")
	}
	if frozen == nil {
		return nil
	}
	if err := taskspec.ValidateTaskRecord(&frozen.request); err != nil {
		return err
	}
	if frozen.request.RootID != s.RootID || frozen.request.TaskID != id || len(frozen.data) == 0 {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func (td *TaskDir) withPartialFenceExclusionContext(ctx context.Context, operation func() (namespacerefusal.NamespaceResolution, error)) (result namespacerefusal.NamespaceResolution, resultErr error) {
	resultErr = td.withConnectorTaskExclusionContext(ctx, true, func() error {
		var err error
		result, err = operation()
		return err
	})
	return result, resultErr
}

// Exact enumeration excludes ALL execution/control evidence, including orphaned
// receipts and native/terminal records; absence of two selected files is not proof.
func (td *TaskDir) provePreparationOnlyContext(ctx context.Context, frozen *RecordedTaskIdentity, acting bool) error {
	directory, err := td.store.openDir(td.Dir)
	if err != nil {
		return err
	}
	return dirscan.Scan(func() error { return ctx.Err() }, directory, func(name string) error {
		switch name {
		case ".admission.lock", ".run.lock":
			_, readErr := td.store.readBytesContext(ctx, filepath.Join(td.Dir, name), 0)
			return readErr
		case lifetimepath.Directory:
			return td.checkPreparationLifetimeContext(ctx, acting)
		case "brief.md", "task.json", "meta.json":
			return td.validatePreparationFragmentContext(ctx, name, frozen)
		default:
			if stagename.Recognized(name) && frozen != nil {
				return td.validatePreparationStageContext(ctx, name, frozen)
			}
			if strayfile.Foreign(directory, name) {
				return nil
			}
			return fmt.Errorf("%w: partial task has unclassified preparation or execution evidence %q", task.ErrEvidenceFault, name)
		}
	})
}

func (td *TaskDir) checkPreparationLifetimeContext(ctx context.Context, acting bool) error {
	path := filepath.Join(td.Dir, lifetimepath.Directory)
	life, err := td.store.openDir(path)
	if err != nil {
		return err
	}
	err = dirscan.Scan(ctx.Err, life, func(child string) error {
		if strayfile.Foreign(life, child) {
			return nil
		}
		if child != lifetimepath.OwnerLockName {
			return fmt.Errorf("%w: partial task has unclassified lifetime evidence %q", task.ErrEvidenceFault, child)
		}
		_, readErr := td.store.readBytesContext(ctx, filepath.Join(path, child), 0)
		return readErr
	})
	// A task directory sync cannot prove a child of lifetime. An empty
	// inventory or the owner lock alone supplies no record to prove.
	if acting && err != nil {
		return td.store.visibleRecordRefusal(path, err)
	}
	return err
}

func (td *TaskDir) validatePreparationFragmentContext(ctx context.Context, name string, frozen *RecordedTaskIdentity) error {
	if name == "task.json" {
		// This exact request buffer was read and decoded under the same owner
		// exclusions. Neither the spec check nor this proof reads a second copy.
		if frozen == nil {
			return task.ErrEvidenceFault
		}
		return ctx.Err()
	}
	limit := int64(controlrecord.MaxControlRecordSize)
	if name == "brief.md" {
		limit = task.MaxBriefSize
	}
	data, err := td.store.readBytesContext(ctx, filepath.Join(td.Dir, name), limit)
	if err != nil {
		return err
	}
	switch name {
	case "brief.md":
		if frozen != nil && !prepared.MatchesBrief(&frozen.request, data) {
			return task.ErrRequestConflict
		}
	case "meta.json":
		var request []byte
		if frozen != nil {
			request = frozen.data
		}
		return prepared.ValidateFragment(td.store.RootID, td.TaskID, data, request)
	}
	return nil
}

func (td *TaskDir) validatePreparationStageContext(ctx context.Context, name string, frozen *RecordedTaskIdentity) error {
	data, err := td.store.readBytesContext(ctx, filepath.Join(td.Dir, name), task.MaxBriefSize)
	if err != nil {
		return err
	}
	return prepared.ValidateStage(td.store.RootID, td.TaskID, &frozen.request, frozen.data, data)
}

func (s *Store) validateRefusedTaskFragmentsContext(ctx context.Context, id string) error {
	exists, err := s.TaskEntryExists(id)
	if err != nil || !exists {
		return err
	}
	td := &TaskDir{store: s, TaskID: id, Dir: filepath.Join(s.Root, "tasks", id)}
	request, err := td.recordedTaskIdentityContext(ctx)
	if err != nil && !task.RecordAbsent(err) {
		return err
	}
	if err = td.provePreparationOnlyContext(ctx, request, false); prooferr.ContextInterruptionOnly(err) {
		return err
	} else if err != nil {
		return prooferr.Classify(task.ErrInvariantFault, err)
	}
	return nil
}

// ReadTaskPreparationOnlyContext classifies exact preparation fragments while
// holding existing task admission/run and any existing lifetime-owner inode.
// It creates no permanent refusal or closure evidence. The caller must already
// hold the runtime admission fence before treating this as transition-quiescent.
func (s *Store) ReadTaskPreparationOnlyContext(ctx context.Context, id string) (preparationOnly bool, resultErr error) {
	defer func() {
		if resultErr != nil {
			preparationOnly = false
		}
	}()
	if err := recordid.ValidateTaskID(id); err != nil {
		return false, err
	}
	if err := s.maintLock.LockSHNonblockingContext(ctx); err != nil {
		return false, err
	}
	defer s.finishConnectorMaintenance(&resultErr)
	td, err := s.newTaskHandle(id, false)
	if err != nil {
		return false, err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	resultErr = td.withTaskObservationExclusionContext(ctx, false, true, func() error {
		evidence, readErr := lifetimeread.LoadEvidence(ctx, td)
		if readErr != nil {
			return readErr
		}
		if !lifetimeread.Empty(evidence) {
			return nil
		}
		identity, readErr := td.recordedTaskIdentityContext(ctx)
		if readErr != nil && !task.RecordAbsent(readErr) {
			return readErr
		}
		if readErr = td.provePreparationOnlyContext(ctx, identity, false); readErr != nil {
			return readErr
		}
		preparationOnly = true
		return nil
	})
	return preparationOnly, resultErr
}
