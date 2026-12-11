package infrastructurehost

import (
	"context"
	"errors"
	"log"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// establishInGUISession relays an outside owner birth to the macOS GUI login
// session when this caller runs in another security session, for example
// over SSH. relayed false means the caller establishes in its own session:
// either it is not outside the GUI session, or no helper ran owner work.
func (r Routing) establishInGUISession(ctx context.Context, target *taskdir.Store, pin taskdir.RootPin, selection infrastructureRoutingSelection, host infrastructureEstablishmentHost, deadline time.Time) (_ infrastructure.EstablishedOwner, relayed bool, _ error) {
	if !macsession.Supported() || macsession.Current().Status() != macsession.StatusNonGUI {
		return infrastructure.EstablishedOwner{}, false, nil
	}
	environment, outside := r.invocation.source.ForwardableEnvironment()
	if !outside {
		return infrastructure.EstablishedOwner{}, false, nil
	}
	runner, err := host.PrepareOutsideRunner(ctx, target)
	if err != nil {
		return infrastructure.EstablishedOwner{}, true, err
	}
	uid := os.Getuid()
	return guiRelayOutcome(guisession.Establish(ctx, guisession.Params{
		Root: pin.Root(), RootID: pin.RootID(), UID: uid,
		Context: selection.reference, Initial: selection.initial, Deadline: deadline,
		Environment: environment, Runner: runner,
		Launcher: guisession.NewNativeLauncher(runner, uid), Report: reportGUISessionCleanup,
	}))
}

// guiRelayOutcome decides whether the caller may still establish locally.
// Only ErrUnavailable proves that no helper ran owner work; any other relay
// failure ends the birth so that a second owner path never starts.
func guiRelayOutcome(established infrastructure.EstablishedOwner, err error) (_ infrastructure.EstablishedOwner, relayed bool, _ error) {
	if errors.Is(err, guisession.ErrUnavailable) {
		log.Printf("delegate: runtime starts outside the macOS GUI login session; Keychain-backed providers may fail to authenticate: %v", err)
		return infrastructure.EstablishedOwner{}, false, nil
	}
	return established, true, err
}

func reportGUISessionCleanup(err error) {
	log.Printf("delegate: GUI session request cleanup deferred: %v", err)
}

// EstablishForwarded is the GUI session helper's establishment: the same
// outside election and contact wait as routing, run inside the GUI session.
func EstablishForwarded(ctx context.Context, target *taskdir.Store, defaultRunner string, request infrastructure.ForwardedEstablishment) (_ infrastructure.EstablishedOwner, resultErr error) {
	host := newInfrastructureEstablishmentHost(defaultRunner, request.Initial)
	attempt, err := infrastructure.EstablishForwardedOutside(ctx, target, request, host)
	if attempt != nil {
		defer func() { resultErr = errors.Join(resultErr, attempt.Close()) }()
	}
	return awaitEstablishedOwner(ctx, attempt, err)
}

// awaitEstablishedOwner turns an outside establishment attempt into the owner
// reference the caller contacts. A clean contact refusal names a live owner.
func awaitEstablishedOwner(ctx context.Context, attempt *infrastructure.StartupAttempt, err error) (infrastructure.EstablishedOwner, error) {
	if attempt == nil {
		if contact, ok := infrastructureRoutingContact(err); ok {
			return infrastructure.EstablishedOwner{Owner: contact}, nil
		}
		return infrastructure.EstablishedOwner{}, err
	}
	if err != nil {
		return infrastructure.EstablishedOwner{}, err
	}
	if err = attempt.WaitForContact(ctx); err != nil {
		return infrastructure.EstablishedOwner{}, err
	}
	reference := attempt.Reference()
	return infrastructure.EstablishedOwner{Owner: reference, InitialResultFor: reference}, nil
}
