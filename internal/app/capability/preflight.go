package capability

import (
	"errors"

	admissionstatic "github.com/hishamkaram/delegation-layer/internal/admission/static"
	"github.com/hishamkaram/delegation-layer/internal/config"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

const (
	PreflightReady       = "ready"
	PreflightBlocked     = "blocked"
	PreflightUnsupported = "unsupported"
)

func Preflight(observed admissionstatic.PreflightResult, err error) (Report, string) {
	var status string
	report := Declared(*observed.Description)
	report.ProviderExecutable = observed.ProviderExecutable
	report.Verification = "preflight"
	report.ReasonCode = "preflight_not_launched"

	if err != nil {
		report.Status = StatusUnsupported
		reason := PreflightRejection(observed, err)
		if reason == "state_placement_rejected" {
			status = PreflightUnsupported
			report.ReasonCode = "state_placement_rejected"
		} else {
			report.ReasonCode = "static_admission_rejected"
			if reason == "authentication_unavailable" {
				status = PreflightBlocked
				report.LiveAcceptance.Status = AcceptanceBlocked
				report.LiveAcceptance.Authentication = AuthenticationBlocked
				report.LiveAcceptance.ReasonCode = "authentication_unavailable"
			} else {
				status = PreflightUnsupported
			}
		}
		return report, status
	}
	status = PreflightReady
	report.Status = StatusReady
	report.ReasonCode = "static_admission_ready"
	report.LiveAcceptance.Authentication = AuthenticationUnknown

	return report, status
}

// PreflightRejection classifies only observed static facts. It makes no
// claim about live authentication or whether a provider turn can execute.
func PreflightRejection(observed admissionstatic.PreflightResult, err error) string {
	if observed.Stage == admissionstatic.PreflightPlacement || errors.Is(err, config.ErrRootWorkspaceOverlap) {
		return "state_placement_rejected"
	}
	if errors.Is(err, providercontract.ErrAuthenticationBlocked) {
		return "authentication_unavailable"
	}
	return "static_admission_rejected"
}
