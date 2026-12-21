package contract

import (
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func RequestDigest(record RequestRecord) string {
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		return ""
	}
	return taskdigest.ComputeSHA256(data)
}

func CanonicalNow(now time.Time) string {
	if now.IsZero() {
		return ""
	}
	return now.UTC().Format(time.RFC3339Nano)
}
