package collectionview

import (
	"errors"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collection"

	"github.com/hishamkaram/delegation-layer/internal/macsession"

	"github.com/hishamkaram/delegation-layer/internal/task"
	authdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/authentication"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestAuthenticationGuidancePreservesCollectionFault(t *testing.T) {
	available := false
	fault := errors.New("storage unavailable")
	for _, release := range []bool{false, true} {
		completion := &collection.CollectionCompletion{Outcome: &taskoutcome.OutcomeRecord{Verdict: task.VerdictRejected, Predicate: predicateref.PredicateRef{Adapter: "claude:print"}, Diagnostics: []outputdiagnostic.OutputDiagnostic{authdiagnostic.ProviderAuthenticationFailureDiagnostic()}}, RecoveryAvailable: &available}
		if release {
			completion.ReleaseError = fault
		} else {
			completion.CollectionError = fault
		}
		result, exitCode, resultErr := Completed(controlresponse.New("collect"), completion, "", fault, macsession.StatusNonGUI)
		if exitCode != 1 || !errors.Is(resultErr, fault) || result.Failure != nil {
			t.Fatalf("operational error lost: %+v", result)
		}
	}
}
