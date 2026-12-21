package publication

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// ReducePublication determines publication state according to the delegation invariants.
func ReducePublication(outcome *taskoutcome.OutcomeRecord, payloadExists bool, payloadLength int64, payloadSHA256 string, seal *exitrecord.ProviderExitRecord) (task.Publication, error) {
	return ReducePublicationWithIdentity(outcome, payloadExists, payloadLength, payloadSHA256, seal, "", "", "", "")
}

func validateOutcomeIdentity(outcome *taskoutcome.OutcomeRecord, expectedRootID, expectedTaskID, expectedSpecSHA256, expectedMetaSHA256 string) error {
	if expectedRootID != "" && outcome.RootID != expectedRootID {
		return fmt.Errorf("%w: root ID mismatch in outcome: got %s, expected %s", recordfault.ErrIdentityMismatch, outcome.RootID, expectedRootID)
	}
	if expectedTaskID != "" && outcome.TaskID != expectedTaskID {
		return fmt.Errorf("%w: task ID mismatch in outcome: got %s, expected %s", recordfault.ErrIdentityMismatch, outcome.TaskID, expectedTaskID)
	}
	if expectedSpecSHA256 != "" && outcome.SpecSHA256 != expectedSpecSHA256 {
		return fmt.Errorf("%w: spec digest mismatch in outcome", recordfault.ErrIdentityMismatch)
	}
	if expectedMetaSHA256 != "" && outcome.MetaSHA256 != expectedMetaSHA256 {
		return fmt.Errorf("%w: meta digest mismatch in outcome", recordfault.ErrIdentityMismatch)
	}
	return nil
}

// ReducePublicationWithIdentity determines publication state and validates expected terminal identity.
func ReducePublicationWithIdentity(outcome *taskoutcome.OutcomeRecord, payloadExists bool, payloadLength int64, payloadSHA256 string, seal *exitrecord.ProviderExitRecord, expectedRootID, expectedTaskID, expectedSpecSHA256, expectedMetaSHA256 string) (task.Publication, error) {
	if outcome != nil {
		if err := taskoutcome.ValidateOutcomeRecord(outcome); err != nil {
			return task.PublicationUnknown, err
		}
		if idErr := validateOutcomeIdentity(outcome, expectedRootID, expectedTaskID, expectedSpecSHA256, expectedMetaSHA256); idErr != nil {
			return task.PublicationUnknown, idErr
		}
		if !payloadExists || outcome.Payload.Length != payloadLength || outcome.Payload.SHA256 != payloadSHA256 {
			return task.PublicationUnknown, task.ErrInvariantFault
		}
		switch outcome.Verdict {
		case task.VerdictCommitted:
			return task.PublicationCommitted, nil
		case task.VerdictRejected:
			return task.PublicationRejected, nil
		default:
			return task.PublicationUnknown, recordfault.ErrInvalidEnum
		}
	}

	if seal != nil {
		if err := exitrecord.ValidateProviderExitRecord(seal); err != nil {
			return task.PublicationUnknown, err
		}
		return task.PublicationPending, nil
	}
	if payloadExists {
		return task.PublicationPending, nil
	}
	return task.PublicationUnknown, nil
}
