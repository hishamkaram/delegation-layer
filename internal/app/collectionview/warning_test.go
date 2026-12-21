package collectionview_test

import (
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/taskview"

	"github.com/hishamkaram/delegation-layer/internal/app/collectionview"

	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskrecheck "github.com/hishamkaram/delegation-layer/internal/task/recheck"
)

func TestSuccessfulOutputDiagnosticsRemainWarnings(t *testing.T) {
	warning := outputdiagnostic.OutputDiagnostic{Code: "optional_usage_unavailable", Message: "optional usage was unavailable"}
	response := controlresponse.New("collect")
	result, code, err := collectionview.Result(response, &taskoutcome.OutcomeRecord{Verdict: task.VerdictCommitted, Diagnostics: []outputdiagnostic.OutputDiagnostic{warning}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if code != 0 || result.Error != "" || len(result.Diagnostics) != 1 {
		t.Fatalf("committed warning became failure: %+v", result)
	}
	response.Outcome = &taskoutcome.OutcomeRecord{Verdict: task.VerdictRejected}
	response.Recheck = &controlresponse.Recheck{Status: taskrecheck.RecheckStatusRecovered}
	taskview.ApplyDiagnostics(&response, []outputdiagnostic.OutputDiagnostic{warning})
	if response.Error != "" || len(response.Diagnostics) != 1 {
		t.Fatalf("recovered warning became failure: %+v", response)
	}
}
