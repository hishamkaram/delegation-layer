package quota

import (
	"strconv"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskquota "github.com/hishamkaram/delegation-layer/internal/task/quota"
)

// Diagnostic is constant: it never carries a reset time, window,
// overage reason, or provider error text.
func Diagnostic() outputdiagnostic.OutputDiagnostic {
	return outputdiagnostic.OutputDiagnostic{
		Code:    "provider_quota_exhausted",
		Message: "Claude reported that its usage quota was exhausted.",
		Field:   "rate_limit_info",
	}
}

// ResetAdvice accepts only a bounded integral Unix reset, never raw telemetry.
func ResetAdvice(value providerjson.Value) *taskquota.QuotaAdvice {
	fields, err := value.Object("rate_limit_info")
	if err != nil {
		return nil
	}
	info, ok := fields["rate_limit_info"]
	if !ok {
		return nil
	}
	values, err := info.Object("status", "resetsAt")
	if err != nil {
		return nil
	}
	reset, ok := values["resetsAt"]
	if !ok {
		return nil
	}
	data, err := reset.Raw(20)
	if err != nil {
		return nil
	}
	seconds, err := strconv.ParseInt(string(data), 10, 64)
	if err != nil || seconds <= 0 || seconds > 253402300799 {
		return nil
	}
	return &taskquota.QuotaAdvice{NotBefore: time.Unix(seconds, 0).UTC().Format(time.RFC3339Nano)}
}
