package dispatchfailure

import (
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	providerrefusal "github.com/hishamkaram/delegation-layer/internal/provider/refusal"
)

func PresentationError(command, record string, cause error) error {
	if command != "dispatch" && command != "continue" {
		return cause
	}
	failure := Classify(cause, record)
	public := PublicError(failure, cause)
	if public == nil {
		return cause
	}
	switch failure.ReasonCode {
	case briefNotFoundReason, briefUnavailableReason, cwdUnavailableReason, noReadyProviderReason, providerrefusal.StatePlacementRejected:
		// The local cause also names the path or each refused provider, which
		// the path-free public text cannot.
		return failureview.Fixed(public.Error()+"\n"+cause.Error(), cause)
	}
	return public
}
