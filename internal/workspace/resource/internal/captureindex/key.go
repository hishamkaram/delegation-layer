package captureindex

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/workspace/internal/recordname"
	obligationrecord "github.com/hishamkaram/delegation-layer/internal/workspace/resource/obligation"
)

const (
	captureNamespacePrefix       = "capture-"
	captureCandidateRecordPrefix = "capture-candidate-"
	captureReceiptRecordPrefix   = "capture-receipt-"
)

type Kind uint8

const (
	Unrelated Kind = iota
	Candidate
	Receipt
)

func CandidateName(operationID string) string {
	return captureCandidateRecordPrefix + operationID + ".json"
}

func ReceiptName(operationID string) string {
	return captureReceiptRecordPrefix + operationID + ".json"
}

func Parse(name string) (string, Kind, error) {
	switch {
	case strings.HasPrefix(name, captureCandidateRecordPrefix):
		id, _, err := recordname.ParseIDName(name, captureCandidateRecordPrefix, ".json")
		return id, Candidate, err
	case strings.HasPrefix(name, captureReceiptRecordPrefix):
		id, _, err := recordname.ParseIDName(name, captureReceiptRecordPrefix, ".json")
		return id, Receipt, err
	case obligationrecord.Owns(name):
		return "", Unrelated, nil
	case strings.HasPrefix(name, captureNamespacePrefix):
		return "", Unrelated, task.ErrEvidenceFault
	default:
		return "", Unrelated, nil
	}
}
