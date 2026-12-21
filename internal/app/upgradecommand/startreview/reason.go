package startreview

import (
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/ownerrefresh"
)

// Accepted-but-uncertain or exhausted native Starts have no replay authority.
// A later queue diagnostic cannot turn that retained operation into a retry.
func StartRequiresReview(reason string) bool {
	switch reason {
	case "predecessor_birth_unknown", "predecessor_boot_changed", "predecessor_boot_unknown", "predecessor_wait_closed", "predecessor_not_ready", "predecessor_pid_mismatch", "predecessor_pair_missing",
		"successor_birth_unknown", "successor_boot_changed", "successor_wait_closed", "successor_pid_mismatch", "successor_not_ready", ownerrefresh.SuccessorStartAccepted:
		return true
	default:
		return false
	}
}
