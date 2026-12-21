package recordcodec

import (
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

// Control records must fit the same serialized ceiling used by every reader.
// Measure canonical JSON, including escapes and its newline, before staging.
// Briefs and streamed payloads do not use this control-only boundary.
func MarshalControl(record any) ([]byte, error) {
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		return nil, err
	}
	if len(data) > controlrecord.MaxControlRecordSize {
		return nil, controlrecord.ErrControlRecordTooBig
	}
	return data, nil
}

func Digest(value any) (string, error) {
	data, err := controlrecord.MarshalCanonical(value)
	if err != nil {
		return "", err
	}
	return taskdigest.ComputeSHA256(data), nil
}
