// Package intentrecord publishes the immutable origin intent after its verified brief chunks.
package intentrecord

import (
	"context"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	peercheck "github.com/hishamkaram/delegation-layer/internal/remote/capability"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type briefChunk struct {
	Index int    `json:"index"`
	Data  []byte `json:"data"`
}

// Digest uses task's canonical JSON contract, independent of framing.
func Digest(intent protocol.Intent) (string, error) {
	if err := intent.Validate(); err != nil {
		return "", err
	}
	data, err := controlrecord.MarshalCanonical(intent)
	if err != nil {
		return "", err
	}
	return taskdigest.ComputeSHA256(data), nil
}

// Save persists chunks first and the immutable intent last. An intent's
// existence therefore implies its exact brief bytes are available for recovery.
func Save(ctx context.Context, records *taskdir.ControlDir, intent protocol.Intent, brief []byte) error {
	var configErr error
	intent.Config, configErr = peercheck.NormalizeOutputSilenceConfig(intent.Config)
	if configErr != nil {
		return configErr
	}

	if _, err := Digest(intent); err != nil {
		return err
	}
	if int64(len(brief)) != intent.Brief.Length || taskdigest.ComputeSHA256(brief) != intent.Brief.SHA256 {
		return protocol.ErrConflict
	}
	// A different recorded winner is a conflict only once its proof succeeds:
	// beside a failed proof it is uncertainty, retried as the same intent.
	return records.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		var existing protocol.Intent
		err := tx.Read("intent.json", &existing)
		if err == nil {
			if verifyErr := tx.Verify("intent.json", intent); verifyErr != nil {
				return errors.Join(tx.Refuse(protocol.ErrConflict), verifyErr)
			}
			return nil
		}
		if !task.RecordAbsent(err) {
			return err
		}
		return saveIntentRecords(tx, intent, brief)
	})
}

func saveIntentRecords(tx *taskdir.ControlTransaction, intent protocol.Intent, brief []byte) error {
	for offset, index := 0, 0; offset < len(brief); index++ {
		end := offset + protocol.MaxDataBytes
		if end > len(brief) {
			end = len(brief)
		}
		chunk := briefChunk{Index: index, Data: brief[offset:end]}
		if _, err := tx.Put(fmt.Sprintf("brief-%06d.json", index), chunk); err != nil {
			return err
		}
		offset = end
	}
	_, err := tx.Put("intent.json", intent)
	return err
}

func Read(tx *taskdir.ControlTransaction) (protocol.Intent, error) {
	var intent protocol.Intent
	if err := tx.Read("intent.json", &intent); err != nil {
		return protocol.Intent{}, err
	}
	return intent, intent.Validate()
}

func Brief(tx *taskdir.ControlTransaction, intent protocol.Intent) ([]byte, error) {
	var err error
	result := make([]byte, 0, int(intent.Brief.Length))
	for index := 0; int64(len(result)) < intent.Brief.Length; index++ {
		var chunk briefChunk
		if err = tx.Read(fmt.Sprintf("brief-%06d.json", index), &chunk); err != nil {
			return nil, err
		}
		remaining := intent.Brief.Length - int64(len(result))
		if chunk.Index != index || len(chunk.Data) == 0 || len(chunk.Data) > protocol.MaxDataBytes || int64(len(chunk.Data)) > remaining {
			return nil, tx.Refuse(protocol.ErrConflict)
		}
		result = append(result, chunk.Data...)
	}
	if taskdigest.ComputeSHA256(result) != intent.Brief.SHA256 {
		return nil, tx.Refuse(protocol.ErrConflict)
	}
	return result, nil
}
