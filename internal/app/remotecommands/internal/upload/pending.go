package upload

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	remotesnapshot "github.com/hishamkaram/delegation-layer/internal/remote/payload/snapshot"
	remotetombstone "github.com/hishamkaram/delegation-layer/internal/remote/payload/tombstone"
	remoteupload "github.com/hishamkaram/delegation-layer/internal/remote/payload/upload"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Pending(ctx context.Context, store *taskdir.Store, intent remoteprotocol.Intent, coordinator remote.Coordinator) (resultErr error) {
	if intent.InputSHA256 == "" {
		return nil
	}
	lease, err := store.AcquireRemoteByteUse(ctx, intent.TaskID, true, false)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, lease.Close()) }()
	retired, err := remotetombstone.OriginRetired(ctx, store, intent.TaskID)
	if err != nil {
		return err
	}
	if retired {
		return nil
	}
	journal, err := store.OpenRemoteReferenceContext(ctx, intent.TaskID, false)
	if err != nil {
		return err
	}
	// A recorded send skips the upload, so the marker is read in a proving
	// transaction. An absent marker costs no barrier.
	markerErr := journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		var sent remote.SendIntent
		return tx.Read("send-intent.json", &sent)
	})
	if err = journal.Close(); err != nil {
		return err
	}
	if markerErr == nil {
		return nil
	}
	if !task.RecordAbsent(markerErr) {
		return markerErr
	}
	manifest, snapshot, err := remotesnapshot.LoadSnapshot(ctx, store, intent.TaskID)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, snapshot.Close()) }()
	digest, err := filemanifest.ManifestSHA256(manifest)
	if err != nil {
		return err
	}
	if digest != intent.InputSHA256 {
		return remoteprotocol.ErrConflict
	}
	_, err = remoteupload.UploadInputs(ctx, coordinator, intent, manifest, snapshot)
	return err
}
