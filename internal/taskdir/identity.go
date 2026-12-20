package taskdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/connectorselect"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prepared"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
)

func (r *ReadOnlyStore) ReadConnectorReceiptContext(ctx context.Context, id string) (*connectorselect.Receipt, error) {
	if err := r.checkReadContext(ctx); err != nil {
		return nil, err
	}
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	data, err := r.store.readBytesContext(ctx, filepath.Join(r.store.Root, "tasks", id, "task.json"), controlrecord.MaxControlRecordSize)
	if err != nil {
		return nil, err
	}
	request, err := prepared.DecodeRequest(r.store.RootID, id, data)
	if err != nil {
		return nil, err
	}
	if request.Origin == nil || request.ConnectorContext == nil {
		return nil, task.ErrRequestConflict
	}
	root, err := r.store.RootTokenContext(ctx)
	if err != nil {
		return nil, err
	}
	if root != request.ConnectorContext.RootToken {
		return nil, taskfault.ErrIdentityMismatch
	}
	identity := RecordedTaskIdentity{request: request, data: data}
	return identity.ConnectorReceipt()
}

func (r *ReadOnlyStore) ConnectorTaskEntryExistsContext(ctx context.Context, id string) (bool, error) {
	if err := r.checkReadContext(ctx); err != nil {
		return false, err
	}
	exists, err := r.store.TaskEntryExists(id)
	return exists, errors.Join(err, ctx.Err())
}

// RecordedTaskIdentity retains one immutable task.json buffer and the request
// decoded from it. Only its Store owner reads the bytes; callers get projections.
// This is read-only attribution, never preparation or launch authority.
type RecordedTaskIdentity struct {
	request taskspec.TaskRecord
	data    []byte
}

func (i *RecordedTaskIdentity) ConnectorReceipt() (*connectorselect.Receipt, error) {
	return connectorselect.Project(i.request, taskdigest.ComputeSHA256(i.data))
}

func (s *Store) RecordedTaskIdentityContext(ctx context.Context, id string) (*RecordedTaskIdentity, error) {
	td, err := s.recordedTaskDirectory(id)
	if err != nil {
		return nil, err
	}
	return td.recordedTaskIdentityContext(ctx)
}

// A partial preparation may not have task locks. This handle only reads
// and proves the saved request; it cannot acquire an execution permit.
func (s *Store) recordedTaskDirectory(id string) (*TaskDir, error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return nil, err
	}
	return &TaskDir{store: s, TaskID: id, Dir: filepath.Join(s.Root, "tasks", id)}, nil
}

func (td *TaskDir) recordedTaskIdentityContext(ctx context.Context) (*RecordedTaskIdentity, error) {
	data, err := td.store.readBytesContext(ctx, filepath.Join(td.Dir, "task.json"), controlrecord.MaxControlRecordSize)
	if err != nil {
		return nil, err
	}
	request, err := prepared.DecodeRequest(td.store.RootID, td.TaskID, data)
	if err != nil {
		return nil, recordfault.Content(err)
	}
	return &RecordedTaskIdentity{request: request, data: data}, ctx.Err()
}

func (td *TaskDir) preparedIdentityCompleteContext(ctx context.Context, identity *RecordedTaskIdentity) error {
	digest, length, err := td.store.readDigestContext(ctx, filepath.Join(td.Dir, "brief.md"), task.MaxBriefSize)
	if err != nil {
		return err
	}
	_, _, _, _, err = td.loadAndValidatePreparedSetWithReader(prepared.Brief{SHA256: digest, Length: length}, func(path string, limit int64) ([]byte, error) {
		if path == filepath.Join(td.Dir, "task.json") {
			if identity == nil {
				return nil, os.ErrNotExist
			}
			return identity.data, ctx.Err()
		}
		return td.store.readBytesContext(ctx, path, limit)
	})
	return errors.Join(err, ctx.Err())
}
