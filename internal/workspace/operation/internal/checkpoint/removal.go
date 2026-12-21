// Package checkpoint validates the original operation's removal sequence and selects replays.
package checkpoint

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
)

// The original checkpoint journal owns its removal attempts: references
// removal-attempt-<sequence>.json contiguous from 1, and at most one qualified
// receipt removal-receipt-<sequence>.json per referenced attempt. The removal
// operation's own journal keeps only its request and lifetime; nothing else
// indexes or points at a current attempt.
const (
	checkpointRemovalNamespace     = "removal-"
	checkpointRemovalAttemptPrefix = "removal-attempt-"
	checkpointRemovalReceiptPrefix = "removal-receipt-"
	checkpointRemovalSequenceWidth = 20
)

// Inventory validates family names, contiguous attempts and receipt coverage.
func Inventory(names []string) (uint64, error) {
	present := make(map[uint64]bool)
	var receipts []uint64
	for _, name := range names {
		if !strings.HasPrefix(name, checkpointRemovalNamespace) {
			continue
		}
		receipt, sequence, parseErr := parseCheckpointRemovalName(name)
		if parseErr != nil {
			return 0, parseErr
		}
		if receipt {
			receipts = append(receipts, sequence)
		} else {
			present[sequence] = true
		}
	}
	head := uint64(len(present))
	for sequence := range present {
		if sequence > head {
			return 0, fmt.Errorf("%w: checkpoint removal attempt %d is not contiguous", task.ErrEvidenceFault, sequence)
		}
	}
	for _, sequence := range receipts {
		if sequence > head {
			return 0, fmt.Errorf("%w: checkpoint removal receipt %d has no registered attempt", task.ErrEvidenceFault, sequence)
		}
	}
	return head, nil
}

func parseCheckpointRemovalName(name string) (receipt bool, sequence uint64, err error) {
	prefix := checkpointRemovalAttemptPrefix
	if strings.HasPrefix(name, checkpointRemovalReceiptPrefix) {
		prefix, receipt = checkpointRemovalReceiptPrefix, true
	} else if !strings.HasPrefix(name, checkpointRemovalAttemptPrefix) {
		return false, 0, fmt.Errorf("%w: unknown checkpoint removal record %q", task.ErrEvidenceFault, name)
	}
	stem, found := strings.CutSuffix(strings.TrimPrefix(name, prefix), ".json")
	if !found || len(stem) != checkpointRemovalSequenceWidth {
		return false, 0, fmt.Errorf("%w: malformed checkpoint removal record %q", task.ErrEvidenceFault, name)
	}
	sequence, err = strconv.ParseUint(stem, 10, 64)
	if err != nil || sequence == 0 || checkpointRemovalName(prefix, sequence) != name {
		return false, 0, fmt.Errorf("%w: malformed checkpoint removal record %q", task.ErrEvidenceFault, name)
	}
	return receipt, sequence, nil
}

func AttemptName(sequence uint64) string {
	return checkpointRemovalName(checkpointRemovalAttemptPrefix, sequence)
}

func ReceiptName(sequence uint64) string {
	return checkpointRemovalName(checkpointRemovalReceiptPrefix, sequence)
}

func checkpointRemovalName(prefix string, sequence uint64) string {
	return fmt.Sprintf("%s%0*d.json", prefix, checkpointRemovalSequenceWidth, sequence)
}

// SelectAttempt selects the exact prior attempt for a replay or reports a changed
// head. A replay takes precedence over the caller's expected head.
func SelectAttempt(attempts []checkpointcontract.CheckpointRemovalReference, operationID string, expectedHead uint64) (existing checkpointcontract.CheckpointRemovalReference, replay, headChanged bool) {
	for _, attempt := range attempts {
		if attempt.OperationID == operationID {
			return attempt, true, false
		}
	}
	return existing, false, uint64(len(attempts)) != expectedHead
}

// Registered checks an exact attempt against the validated, contiguous journal.
func Registered(attempts []checkpointcontract.CheckpointRemovalReference, attempt checkpointcontract.CheckpointRemovalReference) bool {
	return attempt.Sequence != 0 && attempt.Sequence <= uint64(len(attempts)) && attempts[attempt.Sequence-1] == attempt
}

// BindRemoval ties a removal request to the checkpoint creation's subject and root.
func BindRemoval(request contract.OperationRequest, rootID, checkpointID, digest string) error {
	subject := usecontract.Subject{Kind: usecontract.SubjectOperation, ID: checkpointID, SHA256: digest}
	if request.Kind != contract.OperationCheckpointRemove || request.RootID != rootID || request.Subject != subject {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
