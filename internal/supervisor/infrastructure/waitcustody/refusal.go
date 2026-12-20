// Package waitcustody identifies a refusal to claim the selected daemon wait.
package waitcustody

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

var ErrDaemonWaitCustody = errors.New("resident does not own the selected daemon wait")

// Only the exact sentinel leaf, as the host's wire classifier compares it,
// qualifies; an Is alias or a joined fault keeps the original failure.
func Only(err error) bool {
	return prooferr.AllErrorCauses(err, func(cause error) bool {
		return prooferr.ExactCause(cause, ErrDaemonWaitCustody)
	})
}
