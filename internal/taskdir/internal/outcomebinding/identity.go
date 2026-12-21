package outcomebinding

import (
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func Validate(outcome *taskoutcome.OutcomeRecord, root, id string, meta *taskmeta.MetaRecord, specHash, metaHash string) error {
	if err := taskoutcome.ValidateOutcomeRecord(outcome); err != nil {
		return err
	}
	return match(outcome, root, id, meta, specHash, metaHash)
}

func match(outcome *taskoutcome.OutcomeRecord, root, id string, meta *taskmeta.MetaRecord, specHash, metaHash string) error {
	if outcome.RootID != root || outcome.TaskID != id || outcome.SpecSHA256 != specHash || outcome.MetaSHA256 != metaHash {
		return taskfault.ErrIdentityMismatch
	}
	if !outcome.Predicate.Equal(meta.Predicate) {
		return task.ErrIncompatiblePredicate
	}
	return nil
}

// Candidate checks the already schema-validated adversarial descriptor.
func Candidate(candidate *taskoutcome.OutcomeRecord, content []byte, root, id string, meta *taskmeta.MetaRecord, spec, metaHash string) error {
	if err := match(candidate, root, id, meta, spec, metaHash); err != nil {
		return err
	}
	if candidate.Payload.Length != int64(len(content)) || candidate.Payload.SHA256 != taskdigest.ComputeSHA256(content) {
		return task.ErrEvidenceFault
	}
	return nil
}
