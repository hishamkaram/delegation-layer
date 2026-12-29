package taskfacts

import (
	"cmp"
	"time"
)

// SessionClaimant is a task that claimed a conversation. ClaimedAt is zero when
// the claim itself cannot be read.
type SessionClaimant struct {
	TaskID    string
	ClaimedAt time.Time
}

// CompareSessionClaimants orders by claim time for display, unknown times last.
// The clock may have moved between claims, so the order proves no relation.
func CompareSessionClaimants(a, b SessionClaimant) int {
	if a.ClaimedAt.IsZero() != b.ClaimedAt.IsZero() {
		if a.ClaimedAt.IsZero() {
			return 1
		}
		return -1
	}
	return cmp.Or(a.ClaimedAt.Compare(b.ClaimedAt), cmp.Compare(a.TaskID, b.TaskID))
}
