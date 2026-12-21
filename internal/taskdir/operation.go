package taskdir

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/operationrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/workspacepath"
)

// ReadWorkspaceOperationRecord observes one named record of an existing
// workspace operation directory through the pinned root. It never opens or
// creates the operation lock and never writes. present=false with a nil error
// means only that the named entry is absent from the successfully opened and
// validated operation directory; an empty file is present. Every other
// outcome is an error with no data, including a missing operations parent or
// operation directory, an unsafe or oversized entry, cancellation, and any
// descriptor close or maintenance release fault. The record-family owner
// supplies the name and interprets the bytes. Each call is one observation,
// not an atomic inventory of the operation.
func (s *Store) ReadWorkspaceOperationRecord(ctx context.Context, operationID, name string) (data []byte, present bool, err error) {
	return s.readWorkspaceOperationRecord(ctx, operationID, name, (*os.File).Close)
}

func (s *Store) readWorkspaceOperationRecord(ctx context.Context, operationID, name string, closeFile operationrecord.Closer) (data []byte, present bool, err error) {
	if err = recordid.ValidateTaskID(operationID); err != nil {
		return nil, false, err
	}
	if err = recordcodec.ValidateName(name); err != nil {
		return nil, false, err
	}
	ctx, cancel, err := persisttime.Bound(ctx)
	if err != nil {
		return nil, false, err
	}
	defer cancel()
	if err = s.maintLock.LockSH(ctx); err != nil {
		return nil, false, err
	}
	defer func() {
		// A release or lifetime fault invalidates the observation, absence included.
		err = errors.Join(err, s.maintLock.Unlock(), ctx.Err())
		if err != nil {
			data, present = nil, false
		}
	}()
	if err = ctx.Err(); err != nil {
		return nil, false, err
	}
	directory, err := s.openDir(filepath.Join(s.Root, workspacepath.OperationsDirectory, operationID))
	if err != nil {
		return nil, false, fmt.Errorf("opening workspace operation %s: %w", operationID, err)
	}
	data, present, err = operationrecord.ReadPinned(directory, name, closeFile)
	return data, present, errors.Join(err, closeFile(directory))
}
