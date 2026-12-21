package ownercontact

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
)

// Await turns an outside establishment attempt into the owner
// reference the caller contacts. A clean contact refusal names a live owner.
func Await(ctx context.Context, attempt *infrastructure.StartupAttempt, err error) (infrapreparation.EstablishedOwner, error) {
	if attempt == nil {
		if contact, ok := Recognize(err); ok {
			return infrapreparation.EstablishedOwner{Owner: contact}, nil
		}
		return infrapreparation.EstablishedOwner{}, err
	}
	if err != nil {
		return infrapreparation.EstablishedOwner{}, err
	}
	if err = attempt.WaitForContact(ctx); err != nil {
		return infrapreparation.EstablishedOwner{}, err
	}
	reference := attempt.Reference()
	return infrapreparation.EstablishedOwner{Owner: reference, InitialResultFor: reference}, nil
}
