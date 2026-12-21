package protocol

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

// Digest applies the bound and digest to a canonical infrastructure record.
func Digest(data []byte, err error) (string, error) {
	if err != nil {
		return "", err
	}
	if len(data) > controlrecord.MaxControlRecordSize {
		return "", errors.Join(infraorigin.ErrIdentity, controlrecord.ErrControlRecordTooBig)
	}
	return taskdigest.ComputeSHA256(data), nil
}
