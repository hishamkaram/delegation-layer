package submissionresult

import "github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"

// Uncertain reports a submission or reconciliation
// whose proof failed. It keeps pending supervisor ownership and reports no
// admission, row identity, liveness or receipt: none of them is established
// beside the uncertainty.
func Uncertain(observation queueobservation.Observation, err error) (result SubmissionResult) {
	result.WithholdQueue(observation)
	result.Stage, result.Failure = SubmissionObservation, err
	return result
}
