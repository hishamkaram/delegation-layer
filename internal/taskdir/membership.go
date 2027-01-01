package taskdir

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/dirscan"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prepared"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/namespacerefusal"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/originadmission"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/origininventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/stagename"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/strayfile"
)

func (s *Store) OriginInventoryContext(ctx context.Context, gateway, generation, cursor string, limit int, rootToken string) (result origininventory.Page, resultErr error) {
	defer func() {
		if resultErr != nil {
			result = origininventory.Page{}
		}
	}()
	if err := origininventory.ValidateQuery(cursor, limit); err != nil {
		return result, err
	}
	if err := s.maintLock.LockSHNonblockingContext(ctx); err != nil {
		return result, err
	}
	defer s.finishConnectorMaintenance(&resultErr)
	if err := s.requireOriginRootContext(ctx, rootToken); err != nil {
		return result, err
	}
	state, err := s.readOriginAdmissionContext(ctx, gateway)
	if err != nil {
		return result, err
	}
	if !state.MatchesGeneration(generation) {
		return result, task.ErrRequestConflict
	}
	return s.originInventoryPageContext(ctx, *state, cursor, limit)
}

func (s *Store) originTaskEntryContext(ctx context.Context, gateway, id string) (*origininventory.Entry, error) {
	refusal, err := s.ReadNamespaceRefusalContext(ctx, id)
	if err != nil {
		return nil, err
	}
	if refusal != nil {
		return s.originRefusalEntryContext(ctx, gateway, id, refusal)
	}
	td := &TaskDir{store: s, TaskID: id, Dir: filepath.Join(s.Root, "tasks", id)}
	spec, err := s.readBytesContext(ctx, filepath.Join(td.Dir, "task.json"), controlrecord.MaxControlRecordSize)
	if prooferr.DecisionIs(s.ClassifyTaskAbsence(ctx, id, err), taskretirement.ErrTaskPruned) {
		// Retention never retires a Gateway-origin task, so a task retired
		// after enumeration is not a member of any origin inventory.
		return nil, nil
	}
	if task.RecordAbsent(err) {
		return s.originTaskAfterAbsentContext(ctx, gateway, td)
	}
	if err != nil {
		return nil, err
	}
	return s.originTaskSpecContext(ctx, gateway, td, spec)
}

func (s *Store) originTaskAfterAbsentContext(ctx context.Context, gateway string, td *TaskDir) (result *origininventory.Entry, resultErr error) {
	namespace, err := s.openExistingLock(filepath.Join(s.Root, "task-namespace", td.TaskID+".lock"), filelease.LockLevelNone)
	if err != nil {
		return nil, prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("unclassified task entry has no namespace owner: %w", err))
	}
	if err = namespace.LockEXNonblockingContext(ctx); err != nil {
		return nil, errors.Join(err, namespace.CloseIdle())
	}
	defer func() { resultErr = errors.Join(resultErr, s.closeNamespace(namespace)) }()
	refusal, err := s.ReadNamespaceRefusalContext(ctx, td.TaskID)
	if err != nil {
		return nil, err
	}
	if refusal != nil {
		verified, verifyErr := s.verifyNamespaceRefusalOwnedContext(ctx, td.TaskID, refusal)
		if verifyErr != nil {
			return nil, verifyErr
		}
		return origininventory.RefusalEntry(gateway, td.TaskID, verified), nil
	}
	spec, err := s.readBytesContext(ctx, filepath.Join(td.Dir, "task.json"), controlrecord.MaxControlRecordSize)
	if prooferr.ContextInterruptionOnly(err) {
		return nil, err
	}
	if err != nil {
		return nil, prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("unclassified task entry prevents complete inventory: %w", err))
	}
	return s.originTaskSpecContext(ctx, gateway, td, spec)
}

func (s *Store) originTaskSpecContext(ctx context.Context, gateway string, td *TaskDir, spec []byte) (*origininventory.Entry, error) {
	request, err := prepared.DecodeRequest(td.store.RootID, td.TaskID, spec)
	if err != nil {
		return nil, err
	}
	if request.Origin == nil || request.Origin.GatewayID != gateway {
		return nil, nil
	}
	identity := RecordedTaskIdentity{request: request, data: spec}
	receipt, err := identity.ConnectorReceipt()
	if err != nil {
		return nil, err
	}
	root, err := s.RootTokenContext(ctx)
	if err != nil {
		return nil, err
	}
	if receipt.RootToken != root {
		return nil, taskfault.ErrIdentityMismatch
	}
	return &origininventory.Entry{Receipt: receipt, TaskID: td.TaskID, Resolution: "existing", Origin: request.Origin, SpecSHA256: receipt.SpecSHA256, BriefSHA256: receipt.BriefSHA256}, nil
}

func (s *Store) originRefusalEntryContext(ctx context.Context, gateway, id string, expected *namespacerefusal.NamespaceRefusal) (*origininventory.Entry, error) {
	refusal, err := s.verifyExistingNamespaceRefusalContext(ctx, id, expected)
	if err != nil {
		return nil, err
	}
	return origininventory.RefusalEntry(gateway, id, refusal), nil
}

// Passive inventory borrows only the existing maintenance inode. It performs
// no filesystem probes, initialization, repair or task lifecycle transition.
func (r *ReadOnlyStore) OriginInventoryContext(ctx context.Context, gateway, generation, cursor string, limit int, rootToken string) (result origininventory.Page, resultErr error) {
	resultErr = r.withBorrowedConnectorStoreContext(ctx, func(store *Store) error {
		var err error
		result, err = store.OriginInventoryContext(ctx, gateway, generation, cursor, limit, rootToken)
		return err
	})
	return result, resultErr
}

func (s *Store) originMembershipIDsContext(ctx context.Context) ([]origininventory.Member, error) {
	tasks, err := s.scanPrivateDirectoryIDs(ctx, tasksDirectory)
	if err != nil {
		return nil, err
	}
	ids := make([]origininventory.Member, 0, len(tasks))
	for _, id := range tasks {
		ids = append(ids, origininventory.Member{ID: id})
	}
	refusals, err := s.originRefusalIDsContext(ctx)
	if err != nil {
		return nil, err
	}
	return origininventory.Union(ids, refusals), nil
}

func (s *Store) originRefusalIDsContext(ctx context.Context) ([]origininventory.Member, error) {
	directory, err := s.openDir(filepath.Join(s.Root, "task-refusals"))
	if dirscan.Absent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ids := []origininventory.Member{}
	err = dirscan.Scan(ctx.Err, directory, func(name string) error {
		if stagename.Recognized(name) || strayfile.Foreign(directory, name) {
			return nil
		}
		id, record := strings.CutSuffix(name, ".json")
		if validationErr := recordid.ValidateTaskID(id); !record || validationErr != nil {
			entry := entryrefusal.Entry{RootID: s.RootID, Folder: "task-refusals", Kind: "task refusal", Name: name}
			return entry.Unexpected(validationErr)
		}
		ids = append(ids, origininventory.Member{ID: id, Refusal: true})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

func (s *Store) originMembershipEntryContext(ctx context.Context, gateway string, id origininventory.Member) (*origininventory.Entry, error) {
	if !id.Refusal {
		return s.originTaskEntryContext(ctx, gateway, id.ID)
	}
	refusal, err := s.ReadNamespaceRefusalContext(ctx, id.ID)
	if err != nil {
		return nil, err
	}
	if refusal == nil {
		return nil, task.ErrEvidenceFault
	}
	return s.originRefusalEntryContext(ctx, gateway, id.ID, refusal)
}

// Membership is immutable request/refusal identity only. Each decoded entry
// and its canonical JSON buffer are released before the next ID is read;
// only the visitor's bounded output page may retain selected entries.
func (s *Store) scanOriginMembershipContext(ctx context.Context, gateway string, visit func(origininventory.Entry) error) (string, error) {
	ids, err := s.originMembershipIDsContext(ctx)
	if err != nil {
		return "", err
	}
	digest := origininventory.NewDigest()
	for _, id := range ids {
		if err = ctx.Err(); err != nil {
			return "", err
		}
		entry, readErr := s.originMembershipEntryContext(ctx, gateway, id)
		if readErr != nil {
			return "", readErr
		}
		if entry == nil {
			continue
		}
		if err = digest.Append(*entry); err != nil {
			return "", err
		}
		if visit != nil {
			if err = visit(*entry); err != nil {
				return "", err
			}
		}
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	return digest.Finish()
}

func (s *Store) originInventoryPageContext(ctx context.Context, state originadmission.Record, cursor string, limit int) (origininventory.Page, error) {
	page := origininventory.NewPage(cursor, limit)
	membership, err := s.scanOriginMembershipContext(ctx, state.GatewayID, page.Visit)
	if err != nil {
		return origininventory.Page{}, err
	}
	return page.Finish(state, membership)
}
