package taskfacts

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
)

type TaskInspection struct {
	TaskID                 string                     `json:"task_id"`
	BriefExists            bool                       `json:"brief_exists"`
	TaskExists             bool                       `json:"task_exists"`
	MetaExists             bool                       `json:"meta_exists"`
	SubmitExists           bool                       `json:"submit_exists"`
	StartExists            bool                       `json:"start_exists"`
	StartedExists          bool                       `json:"started_exists"`
	SealExists             bool                       `json:"seal_exists"`
	OutcomeExists          bool                       `json:"outcome_exists"`
	PayloadBasename        string                     `json:"payload_basename,omitempty"`
	ExtraPayloadDiagnostic string                     `json:"extra_payload_diagnostic,omitempty"`
	Publication            task.Publication           `json:"publication"`
	Outcome                *taskoutcome.OutcomeRecord `json:"outcome,omitempty"`
}

// Terminal reports whether this inspection has an authoritative publication.
func (insp *TaskInspection) Terminal() bool {
	return insp != nil && insp.Publication.Terminal()
}

// HasPublication includes a seal or an unselected payload awaiting collection.
func (insp *TaskInspection) HasPublication() bool {
	return insp.Publication != task.PublicationUnknown || insp.SealExists || insp.OutcomeExists
}

// AlternatePayload is the other payload to inspect before reporting a winner.
func AlternatePayload(winner *taskoutcome.OutcomeRecord) string {
	other := "result.txt"
	if winner.Payload.Basename == other {
		other = "publish.reject"
	}
	return other
}

// ApplyWinner completes the inspection only after both payloads have been checked.
func (insp *TaskInspection) ApplyWinner(winner *taskoutcome.OutcomeRecord, other string, extra bool) {
	insp.Outcome = winner
	insp.PayloadBasename = winner.Payload.Basename
	if winner.Verdict == task.VerdictCommitted {
		insp.Publication = task.PublicationCommitted
	} else {
		insp.Publication = task.PublicationRejected
	}
	if extra {
		insp.ExtraPayloadDiagnostic = fmt.Sprintf("extra payload %s beside winner %s", other, winner.Payload.Basename)
	}
}
