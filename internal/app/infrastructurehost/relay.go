package infrastructurehost

import (
	"context"
	"errors"
	"log"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/outsidehost"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/ownercontact"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/guirelay"

	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession"
	guilaunchctl "github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/launchctl"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// establishInGUISession relays an outside owner birth to the macOS GUI login
// session when this caller runs in another security session, for example
// over SSH. relayed false means the caller establishes in its own session:
// either it is not outside the GUI session, or no helper ran owner work.
func (r Routing) establishInGUISession(ctx context.Context, target *taskdir.Store, pin taskdir.RootPin, selection infrastructureRoutingSelection, host outsidehost.Host, deadline time.Time) (_ infrapreparation.EstablishedOwner, relayed bool, _ error) {
	if !macsession.Supported() || macsession.Current().Status() != macsession.StatusNonGUI {
		return infrapreparation.EstablishedOwner{}, false, nil
	}
	environment, outside := r.invocation.source.ForwardableEnvironment()
	if !outside {
		return infrapreparation.EstablishedOwner{}, false, nil
	}
	runner, err := host.PrepareOutsideRunner(ctx, target)
	if err != nil {
		return infrapreparation.EstablishedOwner{}, true, err
	}
	uid := os.Getuid()
	return guirelay.Outcome(guisession.Establish(ctx, guisession.Params{
		Root: pin.Root(), RootID: pin.RootID(), UID: uid,
		Context: selection.reference, Initial: selection.initial, Deadline: deadline,
		Environment: environment, Runner: runner,
		Launcher: guilaunchctl.NewNativeLauncher(runner, uid), Report: reportGUISessionCleanup,
	}))
}

func reportGUISessionCleanup(err error) {
	log.Printf("delegate: GUI session request cleanup deferred: %v", err)
}

// EstablishForwarded is the GUI session helper's establishment: the same
// outside election and contact wait as routing, run inside the GUI session.
func EstablishForwarded(ctx context.Context, target *taskdir.Store, defaultRunner string, request infrastructure.ForwardedEstablishment) (_ infrapreparation.EstablishedOwner, resultErr error) {
	host := outsidehost.New(defaultRunner, request.Initial)
	attempt, err := infrastructure.EstablishForwardedOutside(ctx, target, request, host)
	if attempt != nil {
		defer func() { resultErr = errors.Join(resultErr, attempt.Close()) }()
	}
	return ownercontact.Await(ctx, attempt, err)
}
