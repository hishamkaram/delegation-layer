package completionrecord

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func Validate(completion contract.CompletionRecord, result contract.ResultRecord, digest, createdAt string, deadline time.Time) error {
	if completion.SchemaVersion != task.SchemaVersion || completion.RequestSHA256 != digest || completion.NativeExit != NativeExit(result.Reason) {
		return task.ErrEvidenceFault
	}
	data, err := controlrecord.MarshalCanonical(result)
	if err != nil || completion.ResultSHA256 != taskdigest.ComputeSHA256(data) {
		return task.ErrEvidenceFault
	}
	completed, err := contract.CanonicalTimestamp("inspection completion", completion.CompletedAt)
	if err != nil {
		return task.ErrEvidenceFault
	}
	created, err := contract.CanonicalTimestamp("inspection creation", createdAt)
	if err != nil || completed.Before(created) {
		return task.ErrEvidenceFault
	}
	if result.Reason == contract.ResultEligible && !completed.Before(deadline) {
		return task.ErrEvidenceFault
	}
	return nil
}

func NativeExit(reason contract.ResultReason) string {
	if reason == contract.ResultEligible {
		return "successful-exit"
	}
	return "unavailable"
}

func New(result contract.ResultRecord, digest string, now time.Time, reason contract.ResultReason) (contract.CompletionRecord, error) {
	resultBytes, err := controlrecord.MarshalCanonical(result)
	if err != nil {
		return contract.CompletionRecord{}, task.ErrEvidenceFault
	}
	return contract.CompletionRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: digest, ResultSHA256: taskdigest.ComputeSHA256(resultBytes), CompletedAt: contract.CanonicalNow(now), NativeExit: NativeExit(reason)}, nil
}
