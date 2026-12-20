package snapshot

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/bytejournal"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/inputmanifest"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/tombstone"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/remotedata/privatedir"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/opened"
	filesource "github.com/hishamkaram/delegation-layer/internal/remotefiles/source"
	filestage "github.com/hishamkaram/delegation-layer/internal/remotefiles/stage"
	filestream "github.com/hishamkaram/delegation-layer/internal/remotefiles/stream"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func PrepareSnapshot(ctx context.Context, store *taskdir.Store, id, sourcePath string, paths []string) (manifest filemanifest.Manifest, snapshot *os.Root, resultErr error) {
	source, err := os.OpenRoot(sourcePath)
	if err != nil {
		return manifest, nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, source.Close()) }()
	journal, err := store.OpenRemoteReferenceContext(ctx, id, true)
	if err != nil {
		return manifest, nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, journal.Close()) }()
	resultErr = journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if retiredErr := tombstone.CheckTransaction(tx); retiredErr != nil {
			return retiredErr
		}
		layout, layoutErr := bytejournal.SnapshotLayout(tx, true)
		if layoutErr != nil {
			return layoutErr
		}

		var manifestErr error
		manifest, manifestErr = snapshotManifest(ctx, tx, source, paths)
		if manifestErr != nil {
			return manifestErr
		}
		// Storage is created and bytes are frozen outside the journal on the
		// layout and manifest read from it, so those are proven durable first.
		if proofErr := tx.Prove(); proofErr != nil {
			return proofErr
		}
		root, openErr := remotedata.Open(layout, store.Root, store.RootID, id, remotedata.Snapshot, true)
		if openErr != nil {
			return openErr
		}
		openErr = freezeRemoteSnapshot(ctx, root, source, manifest, tx)
		if openErr == nil {
			snapshot, openErr = root.OpenRoot("workspace")
		}
		return errors.Join(openErr, root.Close())
	})
	if resultErr == nil {
		return manifest, snapshot, nil
	}
	if snapshot != nil {
		resultErr = errors.Join(resultErr, snapshot.Close())
	}
	return filemanifest.Manifest{}, nil, resultErr
}

func snapshotManifest(ctx context.Context, tx *taskdir.ControlTransaction, source *os.Root, paths []string) (filemanifest.Manifest, error) {
	var start inputmanifest.Start
	err := tx.Read("manifest-ready.json", &start)
	if err == nil {
		return inputmanifest.Read(tx)
	}
	if !task.RecordAbsent(err) {
		return filemanifest.Manifest{}, err
	}
	// Only source I/O (including a missing file) and cancellation are
	// independent. Validation refusals require proof of the layout read.
	files := filesource.ManifestSource{
		Root:      source,
		MarkFault: func(err error) error { return tx.Independent(err) },
	}
	manifest, err := files.BuildManifest(ctx, paths)
	if err != nil {
		return manifest, err
	}
	return manifest, inputmanifest.Write(tx, &manifest)
}

func freezeRemoteSnapshot(ctx context.Context, root, source *os.Root, manifest filemanifest.Manifest, tx *taskdir.ControlTransaction) (resultErr error) {
	digest, err := filemanifest.ManifestSHA256(manifest)
	if err != nil {
		return err
	}
	var saved inputmanifest.Start
	readErr := tx.Read("frozen.json", &saved)
	if readErr != nil && !task.RecordAbsent(readErr) {
		return readErr
	}
	// The mismatch verdict and the bytes frozen outside the journal are
	// both decided from this read, so it is proven before either.
	if err = tx.Prove(); err != nil {
		return err
	}
	if readErr == nil {
		if saved.SHA256 != digest || saved.Count != len(manifest.Entries) {
			return tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		return nil
	}
	stage, err := filestage.OpenStage(root, manifest)
	if err != nil {
		return err
	}
	for _, entry := range manifest.Entries {
		if err = freezeRemoteFile(ctx, stage, source, entry); err != nil {
			return err
		}
	}
	if err = stage.Commit(ctx); err != nil {
		return err
	}
	execution, err := privatedir.Open(root, "workspace", true)
	if err != nil {
		return err
	}
	err = errors.Join(stage.Materialize(ctx, execution), execution.Close())
	if err != nil {
		return err
	}
	_, err = tx.Put("frozen.json", inputmanifest.Start{SHA256: digest, Count: len(manifest.Entries)})
	return err
}

func freezeRemoteFile(ctx context.Context, stage *filestage.Stage, source *os.Root, entry filemanifest.Entry) (resultErr error) {
	offset, err := stage.Offset(ctx, entry.Path)
	if err != nil {
		return err
	}
	input, err := opened.OpenRegular(source, entry.Path)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, input.Close()) }()
	buffer := make([]byte, filestream.MaxChunkBytes)
	for offset < entry.Size {
		length := min(int64(len(buffer)), entry.Size-offset)
		n, readErr := input.ReadAt(buffer[:length], offset)
		if readErr != nil {
			return readErr
		}
		if err = stage.WriteChunk(ctx, entry.Path, offset, buffer[:n]); err != nil {
			return err
		}
		offset += int64(n)
	}
	return nil
}

// readFrozenManifest reads the manifest and checks it against its frozen
// record. A mismatch decided from these reads is reported only once they are
// proven.
func readFrozenManifest(tx *taskdir.ControlTransaction) (filemanifest.Manifest, error) {
	manifest, err := inputmanifest.Read(tx)
	if err != nil {
		return filemanifest.Manifest{}, err
	}
	var frozen inputmanifest.Start
	if err = tx.Read("frozen.json", &frozen); err != nil {
		return filemanifest.Manifest{}, err
	}
	digest, err := filemanifest.ManifestSHA256(manifest)
	if err != nil {
		return filemanifest.Manifest{}, err
	}
	if frozen.SHA256 != digest || frozen.Count != len(manifest.Entries) {
		return filemanifest.Manifest{}, tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	return manifest, nil
}

// nativeSnapshotFault marks a fault opening snapshot bytes independent of the
// journal records, except their absence.
func nativeSnapshotFault(tx *taskdir.ControlTransaction, err error) error {
	if task.RecordAbsent(err) {
		return err
	}
	return tx.Independent(err)
}

// LoadSnapshot validates and opens the retained immutable input bytes.
func LoadSnapshot(ctx context.Context, store *taskdir.Store, id string) (manifest filemanifest.Manifest, snapshot *os.Root, resultErr error) {
	journal, err := store.OpenRemoteReferenceContext(ctx, id, false)
	if err != nil {
		return manifest, nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, journal.Close()) }()
	resultErr = journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if retiredErr := tombstone.CheckTransaction(tx); retiredErr != nil {
			return retiredErr
		}
		layout, layoutErr := bytejournal.SnapshotLayout(tx, false)
		if layoutErr != nil {
			return layoutErr
		}

		var readErr error
		if manifest, readErr = readFrozenManifest(tx); readErr != nil {
			return readErr
		}
		// Opening the frozen bytes is a native effect on the records read
		// above, which the transaction proves as it returns. Its fault is
		// marked independent so that it survives that proof failing; absence
		// of bytes the records say are frozen is evidence and stays unmarked.
		root, openErr := remotedata.Open(layout, store.Root, store.RootID, id, remotedata.Snapshot, false)
		if openErr != nil {
			return nativeSnapshotFault(tx, openErr)
		}
		snapshot, openErr = root.OpenRoot("workspace")
		return errors.Join(nativeSnapshotFault(tx, openErr), tx.Independent(root.Close()))
	})
	if resultErr == nil {
		return manifest, snapshot, nil
	}
	if snapshot != nil {
		resultErr = errors.Join(resultErr, snapshot.Close())
	}
	return filemanifest.Manifest{}, nil, resultErr
}
