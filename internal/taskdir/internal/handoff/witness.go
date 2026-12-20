package handoff

import (
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
)

func AppendBudget(digests []string, request *stoprecord.StopRequestRecord, observation *stoprecord.StopObservedRecord) ([]string, error) {
	if request == nil || !silencepolicy.IsDeadlineStopCause(request.Cause) || observation == nil || !observation.Terminated {
		return digests, nil
	}
	digest, err := Digest(observation)
	if err != nil {
		return nil, err
	}
	digests = append(digests, digest)
	return digests, nil
}

func Closure(evidence lifetimeclosure.LifetimeEvidence) ([]string, error) {
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err != nil || !closure.Closed() {
		return nil, err
	}
	var digests []string
	if evidence.Termination != nil {
		digest, err := Digest(evidence.Termination)
		if err != nil {
			return nil, err
		}
		digests = append(digests, digest)
	}
	if evidence.WorkerWait != nil {
		digest, err := Digest(evidence.WorkerWait)
		if err != nil {
			return nil, err
		}
		digests = append(digests, digest)
	}
	return digests, nil
}

// Witness is every record family that can prove a session handoff.
type Witness interface {
	*stoprecord.StopObservedRecord | *lifetimerecord.LifetimeTerminationRecord | *lifetimerecord.LifetimeWorkerWaitRecord
}

func Digest[T Witness](record T) (string, error) {
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		return "", err
	}
	return taskdigest.ComputeSHA256(data), nil
}

func ReadFault(err error) error {
	if recordfault.IOFailed(err) {
		return err
	}
	return nil
}
