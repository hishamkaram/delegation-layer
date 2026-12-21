package hostoptions

import (
	"os"
	"runtime"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

// The request handler owns context resolution. This host edge validates its
// selected snapshot and creates detached options; it never reads an epoch
// default. The observation reports canonical readiness/Start, not authority.
func Prepare(expected infraorigin.Origin, artifacts infrastartup.Artifacts, selected infralaunch.LaunchContext, guard infrastructure.ResidentGuards, wait infrastructure.DaemonWaitOwner, callbacks Callbacks) (pueue.Options, *infraobservation.PreparationObservation, error) {
	if guard == nil || wait == nil {
		return pueue.Options{}, nil, os.ErrInvalid
	}
	if _, err := infraorigin.NewOrigin(expected.Root(), expected.RootID()); err != nil {
		return pueue.Options{}, nil, err
	}
	selected = selected.Clone()
	if err := selected.Validate(); err != nil {
		return pueue.Options{}, nil, err
	}
	if selected.Root != expected.Root() || selected.RootID != expected.RootID() || selected.OS != runtime.GOOS {
		return pueue.Options{}, nil, infraorigin.ErrIdentity
	}
	digest, err := selected.Digest()
	if err != nil {
		return pueue.Options{}, nil, err
	}
	observation, err := infraobservation.NewPreparationObservation(guard, infralaunch.LaunchContextReference{SHA256: digest})
	if err != nil {
		return pueue.Options{}, nil, err
	}
	options := Supervisor(artifacts, selected, callbacks)
	options.DaemonStartGuard = observation
	options.PrivateGenerationGuard = guard
	options.DaemonWaitOwner = wait
	options.WaitForPendingClose = true
	return options, observation, nil
}
