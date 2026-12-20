package diagnostic

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/startreview"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	maintenanceguidance "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/guidance"
	maintenanceprojection "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/projection"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"
)

func ApplyDiagnostic(control *controlresponse.SupervisorControl, code int, resultErr error, diagnostic *controlresponse.SupervisorControl, diagnosticErr error) (int, error) {
	maintenanceprojection.AttachDiagnostic(control, diagnostic)
	if diagnosticErr != nil {
		code = 1
		resultErr = supervisorfailure.Public("supervisor upgrade diagnostic failed", errors.Join(resultErr, diagnosticErr))
		control.NextAction = "stop_and_report"
	} else if code == 3 && resultErr == nil && !startreview.StartRequiresReview(control.ReasonCode) {
		maintenanceguidance.ApplyGuidance(control)
	}
	return code, resultErr
}
