package taskview

import (
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskrecheck "github.com/hishamkaram/delegation-layer/internal/task/recheck"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

func statusStrings(insp *taskfacts.TaskInspection) (publication string, outcome *taskoutcome.OutcomeRecord) {
	publication = insp.Publication.String()
	if insp.Outcome != nil {
		copy := *insp.Outcome
		outcome = &copy
	}
	return publication, outcome
}

func FillInspection(response *controlresponse.Envelope, insp *taskfacts.TaskInspection) {
	if insp == nil {
		return
	}
	response.Publication, response.Outcome = statusStrings(insp)
	if insp.Outcome != nil {
		payload := insp.Outcome.Payload
		response.Payload = &payload
		response.EvidenceSHA256 = insp.Outcome.EvidenceSHA256
		ApplyDiagnostics(response, insp.Outcome.Diagnostics)
	}
}

func ApplyDiagnostics(response *controlresponse.Envelope, diagnostics []outputdiagnostic.OutputDiagnostic) {
	if response == nil || len(diagnostics) == 0 {
		return
	}
	response.Diagnostics = outputdiagnostic.CloneOutputDiagnostics(diagnostics)
	rejected := response.Outcome != nil && response.Outcome.Verdict == task.VerdictRejected
	if response.Recheck != nil {
		rejected = response.Recheck.Status == taskrecheck.RecheckStatusRejected
	}
	if rejected && response.Error == "" {
		first := diagnostics[0]
		response.Error = first.Code + ": " + first.Message
	}
}

func Stop(record taskfacts.StopRecord) controlresponse.Stop {
	result := controlresponse.Stop{}
	if record.Request != nil {
		result.RequestID = record.Request.RequestID
		result.Cause = record.Request.Cause
		result.Requested = true
		result.NumericTaskID = copyTaskID(record.Request.NumericTaskID)
	}
	if record.Reply != nil {
		result.Action = record.Reply.Action
		result.Acknowledged = boolPointer(record.Reply.Acknowledged)
		result.Message = record.Reply.Message
		result.Attempted = true
	}
	if record.Observation != nil {
		result.ObservedState = record.Observation.State
		result.Terminated = record.Observation.Terminated
	}
	return result
}

func boolPointer(value bool) *bool {
	return &value
}

func Stops(records []taskfacts.StopRecord) []controlresponse.Stop {
	responses := make([]controlresponse.Stop, 0, len(records))
	for _, record := range records {
		responses = append(responses, Stop(record))
	}
	return responses
}

func copyTaskID(id *int64) *int64 {
	if id == nil {
		return nil
	}
	copied := *id
	return &copied
}
