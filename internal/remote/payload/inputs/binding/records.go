package binding

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/remote/payload/inputmanifest"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Ready struct {
	SHA256 string `json:"sha256"`
	Cwd    string `json:"cwd"`
}

// VerifyInputs is the admission gate for staged inputs: a task is created on
// the stage owner and readiness it finds. Both are verified in one journal
// transaction, which proves them durable before its result reaches the caller.
func VerifyInputs(ctx context.Context, store *taskdir.Store, intent remoteprotocol.Intent, intentSHA string) (resultErr error) {
	if intent.InputSHA256 == "" {
		return nil
	}
	journal, err := store.OpenRemoteInputJournalContext(ctx, intent.TaskID, false)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, journal.Close()) }()
	return journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		return verifyStagedInputs(tx, store, intent, intentSHA)
	})
}

func verifyStagedInputs(tx *taskdir.ControlTransaction, store *taskdir.Store, intent remoteprotocol.Intent, intentSHA string) error {
	var owner remoteStageOwner
	if err := tx.Read("stage-owner.json", &owner); err != nil {
		return err
	}
	if owner.IntentSHA256 != intentSHA || owner.StorageLayout != intent.StorageLayout {
		return tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	expectedCwd, err := remotedata.InputWorkspace(owner.StorageLayout, store.Root, store.RootID, intent.TaskID)
	if err != nil {
		return err
	}
	if expectedCwd != intent.RemoteCwd {
		return tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	var ready Ready
	if err = tx.Read("ready.json", &ready); err != nil {
		return err
	}
	if ready.SHA256 != intent.InputSHA256 || ready.Cwd != intent.RemoteCwd {
		return tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	if err = tx.Verify("stage-owner.json", owner); err != nil {
		return err
	}
	return tx.Verify("ready.json", ready)
}

type remoteStageOwner struct {
	StorageLayout taskremote.RemoteDataLayout `json:"storage_layout,omitempty"`
	IntentSHA256  string                      `json:"intent_sha256"`
}

func Bind(tx *taskdir.ControlTransaction, request remoteprotocol.Request) error {
	if err := taskdigest.ValidateSHA256(request.IntentSHA256); err != nil {
		return err
	}
	owner := remoteStageOwner{IntentSHA256: request.IntentSHA256, StorageLayout: request.StorageLayout}
	var saved remoteStageOwner
	err := tx.Read("stage-owner.json", &saved)
	if err == nil {
		if saved != owner {
			return tx.Refuse(task.ErrRequestConflict)
		}
		return tx.Verify("stage-owner.json", owner)
	}
	if !task.RecordAbsent(err) {
		return err
	}
	if request.Operation != remoteprotocol.StageBegin || request.Transfer.Selector != "manifest" {
		return err
	}
	if request.Manifest == nil {
		return remoteprotocol.ErrProtocol
	}
	if err = filemanifest.ValidateManifest(*request.Manifest); err != nil {
		return err
	}
	// A missing owner cannot authorize adopting previously staged bytes after
	// external deletion of its identity record.
	for _, name := range []string{"manifest.json", "manifest-ready.json", "ready.json"} {
		var previous inputmanifest.Start
		if readErr := tx.Read(name, &previous); !task.RecordAbsent(readErr) {
			return errors.Join(tx.Refuse(task.ErrEvidenceFault), readErr)
		}
	}
	_, err = tx.Put("stage-owner.json", owner)
	return err
}
