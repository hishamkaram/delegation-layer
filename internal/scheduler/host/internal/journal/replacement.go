package journal

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// A replacement renews the saved participant's restart intent. This record
// precedes its epoch under H. Older readers still decode the ordinary epoch,
// and an interrupted publication cannot authorize a different candidate.
type replacement struct {
	Candidate Epoch  `json:"candidate"`
	Operation string `json:"operation"`
	Prior     string `json:"prior"`
}

func replacementName(e Epoch) string { return "replacement-" + e.Epoch + ".json" }

func PublishReplacement(ctx context.Context, control *taskdir.ControlDir, candidate Epoch, operation, prior string) error {
	if operation == "" || recordid.ValidateTaskID(prior) != nil || candidate.Sequence < 2 ||
		candidate.Kind != Managed || candidate.Epoch == prior || candidate.Validate(candidate.RootID) != nil {
		return protocol.ErrIdentity
	}
	r := replacement{Candidate: candidate, Operation: operation, Prior: prior}
	if err := control.WithLock(ctx, r.validatePrevious); err != nil {
		return err
	}
	_, err := Publish(ctx, control, replacementName(candidate), r)
	return err
}

func (r replacement) validatePrevious(tx *taskdir.ControlTransaction) error {
	var previous Epoch
	sequence := r.Candidate.Sequence - 1
	if err := tx.Read(EpochName(sequence), &previous); err != nil {
		return err
	}
	if previous.Sequence != sequence || previous.Kind != Managed || previous.Validate(r.Candidate.RootID) != nil {
		return protocol.ErrIdentity
	}
	if previous.Epoch != r.Prior {
		// The coordinator may have lost power before it saved the new
		// participant. Only this operation's exact replacement can renew it.
		expected := replacement{Candidate: previous, Operation: r.Operation, Prior: r.Prior}
		if err := tx.Verify(replacementName(previous), expected); err != nil {
			return err
		}
	}
	var stopped Stop
	err := tx.Read(StopName(sequence), &stopped)
	if task.RecordAbsent(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !stopped.matches(previous) {
		return protocol.ErrIdentity
	}
	return protocol.ErrPending
}

func Replaces(ctx context.Context, reader StopReader, current Epoch, operation, prior string) (bool, error) {
	if operation == "" || current.Kind != Managed || current.Epoch == prior {
		return false, nil
	}
	name := replacementName(current)
	data, err := reader.ReadSchedulerHostRecordContext(ctx, name)
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var r replacement
	if err = controlrecord.DecodeStrict(data, &r); err != nil {
		return false, err
	}
	if r.Candidate != current || r.Operation == "" || recordid.ValidateTaskID(r.Prior) != nil {
		return false, protocol.ErrIdentity
	}
	expected, err := controlrecord.MarshalCanonical(r)
	if err != nil {
		return false, err
	}
	if err = reader.VerifySchedulerHostRecordContext(ctx, name, expected); err != nil {
		return false, err
	}
	return r.Operation == operation && r.Prior == prior, nil
}
