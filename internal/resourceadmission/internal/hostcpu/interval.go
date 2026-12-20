package hostcpu

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
)

func Interval(elapsed time.Duration, result Evaluation) resourceadmission.HostCPUInterval {
	interval := resourceadmission.HostCPUInterval{
		ElapsedMilliseconds: elapsed.Milliseconds(),
		BusyDelta:           result.BusyDelta, TotalDelta: result.TotalDelta, BusyFraction: result.BusyFraction,
		Classification: resourceadmission.CPUIntervalUnavailable, UnavailableReason: result.Outcome.Reason,
	}
	switch result.Outcome.State {
	case verdict.StateHot:
		interval.Classification = resourceadmission.CPUIntervalHot
	case verdict.StateClear:
		interval.Classification = resourceadmission.CPUIntervalClear
	case verdict.StateUnknown, verdict.StateCritical, verdict.StateSkipped:
	}
	return interval
}
