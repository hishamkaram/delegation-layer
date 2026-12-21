package bytejournal

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/inputmanifest"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func SnapshotLayout(tx *taskdir.ControlTransaction, create bool) (taskremote.RemoteDataLayout, error) {
	var record taskremote.RemoteOriginLayout
	err := tx.Read("origin-layout.json", &record)
	if err == nil {
		return record.StorageLayout, record.StorageLayout.Validate()
	}
	if !task.RecordAbsent(err) {
		return 0, err
	}
	var ready inputmanifest.Start
	err = tx.Read("manifest-ready.json", &ready)
	if err == nil {
		return taskremote.RemoteDataLegacy, nil
	}
	if !task.RecordAbsent(err) {
		return 0, err
	}
	if !create {
		return 0, err
	}
	record.StorageLayout = taskremote.RemoteDataOrganized
	_, err = tx.Put("origin-layout.json", record)
	return record.StorageLayout, err
}

func CurrentLayout(ctx context.Context, reader *taskdir.ReadOnlyStore, id string, role remotedata.Role) (taskremote.RemoteDataLayout, error) {
	if role == remotedata.Destination {
		request, err := reader.ReadTaskRequest(ctx, id)
		if err != nil {
			return 0, err
		}
		if request.Remote == nil {
			return 0, taskfault.ErrIdentityMismatch
		}
		return request.Remote.StorageLayout, request.Remote.StorageLayout.Validate()
	}
	if role != remotedata.Origin {
		return 0, task.ErrEvidenceFault
	}
	var record taskremote.RemoteOriginLayout
	err := reader.ReadRemoteRecord(ctx, id, true, false, "origin-layout.json", &record)
	if err == nil {
		return record.StorageLayout, record.StorageLayout.Validate()
	}
	if !task.RecordAbsent(err) {
		return 0, err
	}
	var ready inputmanifest.Start
	err = reader.ReadRemoteRecord(ctx, id, true, false, "manifest-ready.json", &ready)
	return taskremote.RemoteDataLegacy, err
}

func OriginWithoutSnapshot(ctx context.Context, reader *taskdir.ReadOnlyStore, id string) (bool, error) {
	facts, err := remote.ReadOriginAdmission(ctx, reader, id)
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return facts.Intent.InputSHA256 == "", nil
}
