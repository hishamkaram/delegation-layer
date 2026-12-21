package launchselection

import (
	"runtime"

	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Reference(defaultReference, requested infralaunch.LaunchContextReference) infralaunch.LaunchContextReference {
	reference := requested
	if reference == (infralaunch.LaunchContextReference{}) {
		reference = defaultReference
	}
	return reference
}

func Validate(record infralaunch.LaunchContext, reference infralaunch.LaunchContextReference, pin taskdir.RootPin) error {
	if record.OS != runtime.GOOS {
		return infraorigin.ErrIdentity
	}
	return reference.ValidateContext(record, pin.Root(), pin.RootID())
}

// ValidateEntry binds the original root-owner birth to its native context.
// Later preparations select and validate their own request contexts.
func ValidateEntry(intent infrastartup.StartupIntent, launchContext infralaunch.LaunchContext) error {
	if intent.Inputs.Kind != infrastartup.StartupRootOwner || launchContext.OS != runtime.GOOS {
		return infraorigin.ErrIdentity
	}
	if err := intent.Validate(); err != nil {
		return err
	}
	return intent.Inputs.Context.ValidateContext(launchContext, intent.Inputs.Root, intent.Inputs.RootID)
}
