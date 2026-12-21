package outcome

import (
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

func Rejected(reason string) taskinterpretation.Interpretation {
	return taskinterpretation.Interpretation{Verdict: task.VerdictRejected, Refusal: reason}
}

func RejectedWithUsage(reason string, usage []taskusage.UsageMetadata) taskinterpretation.Interpretation {
	result := Rejected(reason)
	result.Usage = usage
	return result
}
