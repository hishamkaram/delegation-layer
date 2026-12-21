package sessionref

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/providerref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestReadOnlyContinuationSessionSelectionKeepsImmediatePredecessorAndEvidenceSource(t *testing.T) {
	request := &taskspec.TaskRecord{TaskID: "immediate", PriorSession: &taskspec.PriorSession{Provider: "fixture", ConversationID: "recorded", PredecessorTaskID: "older"}}
	observed := &providerref.ProviderRefRecord{Provider: "fixture", ConversationID: "observed"}
	prior, source, err := FromEvidence(request, observed, false)
	if err != nil || prior.ConversationID != "observed" || prior.PredecessorTaskID != "immediate" || source != ContinuationSessionObserved {
		t.Fatalf("observed session selection changed: %+v %s %v", prior, source, err)
	}
	prior, source, err = FromEvidence(request, nil, true)
	if err != nil || prior.ConversationID != "recorded" || prior.PredecessorTaskID != "immediate" || source != ContinuationSessionRecordedInput {
		t.Fatalf("recorded session fallback changed: %+v %s %v", prior, source, err)
	}
	if _, _, err := FromEvidence(request, nil, false); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unproven absence selected recorded session: %v", err)
	}
	request.PriorSession = nil
	if _, _, err := FromEvidence(request, nil, true); !errors.Is(err, ErrPredecessorSessionAbsent) {
		t.Fatalf("genuine session absence lost: %v", err)
	}
}
