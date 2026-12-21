// Package recordname owns the on-disk names of the inspection operation journal.
package recordname

const (
	Request           = "request.json"
	Submission        = "submission.json"
	Start             = "start.json"
	Receipt           = "receipt.json"
	WorkerUpgrade     = "worker-upgrade.json"
	Result            = "result.json"
	Completion        = "completion.json"
	Refusal           = "refusal.json"
	WorkerObservation = "worker-observation.json"
	StopRequest       = "stop-request.json"
	StopReply         = "stop-reply.json"
	StopObservation   = "stop-observation.json"
	Disposition       = "operator-disposition.json"
)
