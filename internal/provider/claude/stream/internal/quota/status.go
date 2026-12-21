package quota

import (
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

const (
	// claudeRateLimitRejected is the only rate_limit_info status that the
	// follow-up policy correlates with a root api_error result. Warnings and
	// every other or unknown status never state an exhausted quota.
	claudeRateLimitRejected       = "rejected"
	claudeRateLimitStatusMaxBytes = 64
)

func Rejected(value providerjson.Value) bool {
	fields, err := value.Object("rate_limit_info")
	if err != nil {
		return false
	}
	info, ok := fields["rate_limit_info"]
	if !ok || providerjson.IsBoundedNull(info) {
		return false
	}
	infoFields, err := info.Object("status")
	if err != nil {
		return false
	}
	status, present, err := streamfield.OptionalString(infoFields, "status", claudeRateLimitStatusMaxBytes)
	return err == nil && present && status == claudeRateLimitRejected
}
