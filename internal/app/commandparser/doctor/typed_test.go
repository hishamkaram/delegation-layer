package doctor_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
)

func TestWorkbenchDoctorRejectsInvalidTypedRequestBeforeObservation(t *testing.T) {
	report, code := app.NewWorkbench(app.Dependencies{}).Doctor(app.Arguments{Values: commandinput.Values{Provider: "codex:exec"}})
	if code != 2 || len(report.Issues) != 1 || report.Issues[0].Code != "invalid_request" || report.Provider != nil {
		t.Fatalf("invalid typed doctor reached observation: code=%d report=%+v", code, report)
	}
}
