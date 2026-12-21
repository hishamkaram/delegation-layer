package resultrecord

import (
	"encoding/json"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	projected "github.com/hishamkaram/delegation-layer/internal/inspection/contract/projection"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func New(reason contract.ResultReason, facts json.RawMessage, digest string, limits ...int) (contract.ResultRecord, error) {
	result := contract.ResultRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: digest, Reason: reason, Facts: map[string]json.RawMessage{}}
	if reason == contract.ResultEligible || len(facts) != 0 {
		if controlrecord.ValidateJSONStructure(facts) != nil || json.Unmarshal(facts, &result.Facts) != nil || result.Facts == nil {
			return contract.ResultRecord{}, task.ErrEvidenceFault
		}
	}
	if _, err := Validate(result, digest, limits...); err != nil {
		return contract.ResultRecord{}, err
	}
	return result, nil
}

func Validate(record contract.ResultRecord, digest string, limits ...int) (json.RawMessage, error) {
	if record.SchemaVersion != task.SchemaVersion || record.RequestSHA256 != digest {
		return nil, task.ErrEvidenceFault
	}
	switch record.Reason {
	case contract.ResultEligible:
		facts, err := CanonicalFacts(record, limits...)
		if err != nil {
			return nil, task.ErrEvidenceFault
		}
		return facts, nil
	case contract.ResultUnavailable, contract.ResultExpired:
		if len(record.Facts) != 0 {
			return nil, task.ErrEvidenceFault
		}
		return nil, nil
	default:
		return nil, task.ErrEvidenceFault
	}
}

func CanonicalFacts(result contract.ResultRecord, limits ...int) (json.RawMessage, error) {
	data, err := controlrecord.MarshalCanonical(result.Facts)
	if err != nil {
		return nil, task.ErrEvidenceFault
	}
	return projected.CanonicalFactsWithin(data, projected.InspectionFactsLimit(limits))
}
