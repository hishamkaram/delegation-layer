package publicationview

import (
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/taskview"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
)

// ForRunner attaches the exact persisted or newly published outcome.
func ForRunner(response *controlresponse.Envelope, outcome *taskoutcome.OutcomeRecord) {
	bind(response, outcome)
	mark(response, outcome)
}

// ForCollection adds diagnostics before reporting the publication status.
func ForCollection(response *controlresponse.Envelope, outcome *taskoutcome.OutcomeRecord) bool {
	bind(response, outcome)
	taskview.ApplyDiagnostics(response, outcome.Diagnostics)
	return mark(response, outcome)
}

func bind(response *controlresponse.Envelope, outcome *taskoutcome.OutcomeRecord) {
	response.Outcome = outcome
	response.Payload = &outcome.Payload
	response.EvidenceSHA256 = outcome.EvidenceSHA256
}

func mark(response *controlresponse.Envelope, outcome *taskoutcome.OutcomeRecord) bool {
	if outcome.Verdict == task.VerdictCommitted {
		response.Publication = task.PublicationCommitted.String()
		return true
	}
	response.Publication = task.PublicationRejected.String()
	return false
}
