package rootbinding

import (
	"bytes"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// RequireCandidate classifies the observed winner. A match still requires a fresh root pin and directory proof.
func RequireCandidate(winner, previous, candidate []byte, err, cause error) error {
	if err == nil {
		_, err = Decode(winner)
	}
	if err != nil {
		return prooferr.JoinOutcome(fmt.Errorf("%w: root replacement unreadable: %w", prooferr.ErrUncertainDurability, prooferr.RecordObservation(err)), cause)
	}
	if bytes.Equal(winner, candidate) {
		return nil
	}
	if bytes.Equal(winner, previous) {
		return prooferr.JoinOutcome(fmt.Errorf("%w: root context replacement did not commit", prooferr.ErrUncertainDurability), cause)
	}
	return prooferr.Classify(fmt.Errorf("%w: root replacement has a conflicting winner", task.ErrInvariantFault), cause)
}
