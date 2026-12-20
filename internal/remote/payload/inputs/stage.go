package inputs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/inputmanifest"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/inputs/binding"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/tombstone"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/remotedata/privatedir"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	filestage "github.com/hishamkaram/delegation-layer/internal/remotefiles/stage"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Stage(ctx context.Context, store *taskdir.Store, request remoteprotocol.Request, response remoteprotocol.Response) (remoteprotocol.Response, error) {
	if err := request.StorageLayout.Validate(); err != nil {
		return response, err
	}
	journal, err := store.OpenRemoteInputJournalContext(ctx, request.TaskID, true)
	if err != nil {
		return response, err
	}
	// The receipt is decided from journal records the transaction proves as
	// it returns, so it reaches the caller only when that proof succeeds.
	transaction := func(fn func(*taskdir.ControlTransaction) error) error { return journal.WithLock(ctx, fn) }
	staged, operationErr := taskdir.ControlValue(transaction, func(tx *taskdir.ControlTransaction) (remoteprotocol.Response, error) {
		next := response
		return next, stageTransaction(ctx, store, request, tx, &next)
	})
	if operationErr == nil {
		response = staged
	}
	return response, errors.Join(operationErr, journal.Close())
}

func stageTransaction(ctx context.Context, store *taskdir.Store, request remoteprotocol.Request, tx *taskdir.ControlTransaction, staged *remoteprotocol.Response) error {
	if err := tombstone.CheckTransaction(tx); err != nil {
		return err
	}
	if err := binding.Bind(tx, request); err != nil {
		return err
	}
	if request.Operation == remoteprotocol.StageBegin && request.Transfer.Selector == "manifest" {
		return inputmanifest.Write(tx, request.Manifest)
	}
	manifest, err := inputmanifest.Read(tx)
	if err != nil {
		return err
	}
	// Staged bytes are written outside the journal on the owner and
	// manifest read above, so both are proven durable first.
	if err = tx.Prove(); err != nil {
		return err
	}
	root, err := remotedata.Open(request.StorageLayout, store.Root, store.RootID, request.TaskID, remotedata.Inputs, true)
	if err != nil {
		return err
	}
	err = operateRemoteStage(ctx, store, request, manifest, tx, root, staged)
	return errors.Join(err, root.Close())
}

func operateRemoteStage(ctx context.Context, store *taskdir.Store, request remoteprotocol.Request, manifest filemanifest.Manifest, tx *taskdir.ControlTransaction, root *os.Root, response *remoteprotocol.Response) error {
	stage, err := filestage.OpenStage(root, manifest)
	if err != nil {
		return err
	}
	selector := request.Transfer.Selector
	if request.Operation == remoteprotocol.StageCommit && selector == "inputs" {
		return commitRemoteInputs(ctx, store, request.TaskID, request.StorageLayout, manifest, tx, root, stage, response)
	}
	name, ok := strings.CutPrefix(selector, "input:")
	if !ok {
		return fmt.Errorf("unsupported input selector")
	}
	var offset int64
	switch request.Operation {
	case remoteprotocol.StageBegin:
		offset, err = stage.Offset(ctx, name)
	case remoteprotocol.StageChunk:
		err = stage.WriteChunk(ctx, name, request.Transfer.Offset, request.Data)
		if err == nil {
			offset, err = stage.Offset(ctx, name)
		}
	case remoteprotocol.Hello, remoteprotocol.Prepare, remoteprotocol.Admit, remoteprotocol.Reconcile, remoteprotocol.Status, remoteprotocol.Collect, remoteprotocol.Cancel, remoteprotocol.Events, remoteprotocol.Reply, remoteprotocol.Steer, remoteprotocol.StageCommit, remoteprotocol.Download, remoteprotocol.Usage, remoteprotocol.Retire:
		return remoteprotocol.ErrProtocol
	}
	if err == nil {
		response.Transfer = &remoteprotocol.TransferReceipt{Offset: offset}
	}
	return err
}

func commitRemoteInputs(ctx context.Context, store *taskdir.Store, id string, layout taskremote.RemoteDataLayout, manifest filemanifest.Manifest, tx *taskdir.ControlTransaction, root *os.Root, stage *filestage.Stage, response *remoteprotocol.Response) error {
	digest, err := filemanifest.ManifestSHA256(manifest)
	if err != nil {
		return err
	}
	cwd, err := remotedata.InputWorkspace(layout, store.Root, store.RootID, id)
	if err != nil {
		return err
	}
	expected := binding.Ready{SHA256: digest, Cwd: cwd}
	var saved binding.Ready
	readErr := tx.Read("ready.json", &saved)
	if readErr != nil && !task.RecordAbsent(readErr) {
		return readErr
	}
	// The mismatch verdict and the workspace materialized outside the
	// journal are both decided from this read, so it is proven before either.
	if err = tx.Prove(); err != nil {
		return err
	}
	if readErr == nil {
		if saved != expected {
			return tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		response.Transfer = &remoteprotocol.TransferReceipt{Complete: true, Descriptor: remoteprotocol.Descriptor{Name: saved.Cwd, SHA256: digest}}
		return nil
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
	if _, err = tx.Put("ready.json", expected); err != nil {
		return err
	}
	response.Transfer = &remoteprotocol.TransferReceipt{Complete: true, Descriptor: remoteprotocol.Descriptor{Name: expected.Cwd, SHA256: digest}}
	return nil
}
