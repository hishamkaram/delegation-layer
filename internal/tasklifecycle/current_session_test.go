package tasklifecycle

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestReadOnlyContinuationSessionSelectionKeepsImmediatePredecessorAndEvidenceSource(t *testing.T) {
	request := &task.TaskRecord{TaskID: "immediate", PriorSession: &task.PriorSession{Provider: "fixture", ConversationID: "recorded", PredecessorTaskID: "older"}}
	observed := &task.ProviderRefRecord{Provider: "fixture", ConversationID: "observed"}
	prior, source, err := continuationSessionFromEvidence(request, observed, false)
	if err != nil || prior.ConversationID != "observed" || prior.PredecessorTaskID != "immediate" || source != ContinuationSessionObserved {
		t.Fatalf("observed session selection changed: %+v %s %v", prior, source, err)
	}
	prior, source, err = continuationSessionFromEvidence(request, nil, true)
	if err != nil || prior.ConversationID != "recorded" || prior.PredecessorTaskID != "immediate" || source != ContinuationSessionRecordedInput {
		t.Fatalf("recorded session fallback changed: %+v %s %v", prior, source, err)
	}
	if _, _, err := continuationSessionFromEvidence(request, nil, false); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unproven absence selected recorded session: %v", err)
	}
	request.PriorSession = nil
	if _, _, err := continuationSessionFromEvidence(request, nil, true); !errors.Is(err, errPredecessorSessionAbsent) {
		t.Fatalf("genuine session absence lost: %v", err)
	}
}
