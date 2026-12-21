package control

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	bindingrecovery "github.com/hishamkaram/delegation-layer/internal/supervisor/binding/recovery"
	supervisorconfig "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/control/internal/launchcontext"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	supervisortime "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

var ErrInfrastructureAuthorityUnavailable = errors.New("independent infrastructure authority unavailable")

// UpgradeRouting is explicit maintenance authority, separate from ordinary
// admission. One request advances only the root's canonical upgrade journal.
type UpgradeRouting interface {
	UpgradeOwn(context.Context, *taskdir.Store, infralaunch.LaunchContext, infraupgrade.UpgradeRequest, bool) (infraupgrade.UpgradeOutcome, error)
}

func (r ControlRuntime) UpgradeOwn(ctx context.Context, store *taskdir.Store, request infraupgrade.UpgradeRequest, refreshOwner bool) (infraupgrade.UpgradeOutcome, error) {
	if ctx == nil || store == nil {
		return infraupgrade.UpgradeOutcome{}, os.ErrInvalid
	}
	operation, cancel := supervisortime.ControlContextWithParent(ctx, r.Options)
	defer cancel()
	pin, err := store.PinRootContext(operation)
	if err != nil {
		return infraupgrade.UpgradeOutcome{}, infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientRecords, false, err)
	}
	routing, ok := r.Routing.(UpgradeRouting)
	if !ok {
		return infraupgrade.UpgradeOutcome{}, infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientRoutingValidation, false, ErrInfrastructureAuthorityUnavailable)
	}
	client, _, err := installation.ResolvePrivateSupervisorExecutables(r.Lookup)
	if err != nil {
		return infraupgrade.UpgradeOutcome{}, infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientInstallationSelection, false, err)
	}
	selected, err := launchcontext.Capture(pin, r.Options, client)
	if err != nil {
		return infraupgrade.UpgradeOutcome{}, infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientContextCapture, false, err)
	}
	outcome, contactErr := routing.UpgradeOwn(operation, store, selected, request, refreshOwner)
	return outcome, errors.Join(contactErr, outcome.Validate(), CheckInfrastructureTarget(operation, store, pin))
}

// ControlRuntime owns invocation configuration, not supervisor state. The root
// journals and canonical preparation own that state; Routing owns independent
// contact. Healthy local observation needs no resident or artifact selection.
type ControlRuntime struct {
	Options   pueue.Options
	Lookup    installation.ExecutableLookup
	Routing   supervisorconfig.OwnerRouting
	OpenStore supervisorconfig.StoreOpener
}

// OpenSaved owns only an otherwise unavailable Store handle for this contact.
// Callers already borrowing a Store use RecoverSaved directly.
func (r ControlRuntime) OpenSaved(ctx context.Context, root string, saved supervisorref.SupervisorRef, source infrabinding.SavedBindingSource) (client *pueue.Client, resultErr error) {
	if ctx == nil {
		return nil, os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !supervisorroot.IsPrivateConfig(root, saved.ConfigPath) {
		return supervisorbinding.NewClient(ctx, root, saved, r.Options, r.Lookup)
	}
	if r.OpenStore == nil {
		return nil, ErrInfrastructureAuthorityUnavailable
	}
	operation, cancel := supervisortime.ControlContextWithParent(ctx, r.Options)
	defer cancel()
	store, err := r.OpenStore(operation, root)
	if err != nil {
		return nil, err
	}
	defer func() {
		if !taskdir.CleanupRetainsStore(resultErr, store) {
			resultErr = errors.Join(resultErr, store.Close())
		}
	}()
	return r.RecoverSaved(operation, store, saved, source)
}

// PreparePrivateAdmission borrows store. It observes locally, routes a missing
// preparation before taking target transition locks, then observes readiness
// again through the same canonical gate. It never enters a local transition.
// Any nonnil client, including alongside an error, remains caller-owned.
func (r ControlRuntime) PreparePrivateAdmission(ctx context.Context, store *taskdir.Store) (*pueue.Client, error) {
	if ctx == nil || store == nil {
		return nil, os.ErrInvalid
	}
	operation, cancel := supervisortime.ControlContextWithParent(ctx, r.Options)
	defer cancel()
	pin, err := store.PinRootContext(operation)
	if err != nil {
		return nil, err
	}
	client, err := r.probeAdmission(operation, store, pin)
	if err != nil || client != nil {
		return client, err
	}
	if r.Routing == nil {
		return nil, ErrInfrastructureAuthorityUnavailable
	}
	selected, err := r.captureLaunchContext(pin)
	if err != nil {
		return nil, err
	}
	disposition, err := r.Routing.EnsurePrivate(operation, store, selected)
	if err != nil {
		return nil, err
	}
	if err = disposition.Validate(); err != nil {
		return nil, err
	}
	if err = CheckInfrastructureTarget(operation, store, pin); err != nil {
		return nil, err
	}
	client, err = r.probeAdmission(operation, store, pin)
	if err != nil || client != nil {
		return client, err
	}
	return nil, fmt.Errorf("%w: resident reply has no verified ready supervisor", ErrInfrastructureAuthorityUnavailable)
}

// RecoverSaved observes the exact saved generation before contacting its owner.
// The locator names a durable record which that owner must independently read.
func (r ControlRuntime) RecoverSaved(ctx context.Context, store *taskdir.Store, saved supervisorref.SupervisorRef, source infrabinding.SavedBindingSource) (*pueue.Client, error) {
	return r.recoverSaved(ctx, store, saved, source, pueue.ProbeSavedPrivateCompatible)
}

// RecoverSavedTaskObservation borrows the caller's Store and may observe an
// equivalent recovery alias. Callers must determine maintenance eligibility
// separately; the alias grants no submission or cleanup authority.
func (r ControlRuntime) RecoverSavedTaskObservation(ctx context.Context, store *taskdir.Store, saved supervisorref.SupervisorRef, source infrabinding.SavedBindingSource) (*pueue.Client, error) {
	return r.recoverSaved(ctx, store, saved, source, pueue.ProbeSavedPrivateTaskObservation)
}

type savedPrivateProbe func(context.Context, string, supervisorref.SupervisorRef, pueue.Options, pueue.CompatiblePairSelector) (*pueue.Client, error)

func (r ControlRuntime) recoverSaved(ctx context.Context, store *taskdir.Store, saved supervisorref.SupervisorRef, source infrabinding.SavedBindingSource, probe savedPrivateProbe) (*pueue.Client, error) {
	if ctx == nil || store == nil {
		return nil, os.ErrInvalid
	}
	if !supervisorroot.IsPrivateConfig(store.Root, saved.ConfigPath) {
		return supervisorbinding.NewClient(ctx, store.Root, saved, r.Options, r.Lookup)
	}
	operation, cancel := supervisortime.ControlContextWithParent(ctx, r.Options)
	defer cancel()
	pin, err := store.PinRootContext(operation)
	if err != nil {
		return nil, err
	}
	client, err := r.probeSavedWith(operation, store, pin, saved, probe)
	if err != nil || client != nil {
		return client, err
	}
	if err = source.ValidateBinding(saved); err != nil {
		return nil, err
	}
	if source.RootID != pin.RootID() {
		return nil, infraorigin.ErrIdentity
	}
	if r.Routing == nil {
		return nil, ErrInfrastructureAuthorityUnavailable
	}
	selected, err := r.captureLaunchContext(pin)
	if err != nil {
		return nil, err
	}
	disposition, err := r.Routing.RecoverSaved(operation, store, selected, source)
	if err != nil {
		return nil, err
	}
	if err = disposition.Validate(); err != nil {
		return nil, err
	}
	client, err = r.probeSavedWith(operation, store, pin, saved, probe)
	if err != nil || client != nil {
		return client, err
	}
	return nil, fmt.Errorf("%w: saved preparation reply has no verified ready supervisor", ErrInfrastructureAuthorityUnavailable)
}

func (r ControlRuntime) probeSavedWith(ctx context.Context, store *taskdir.Store, pin taskdir.RootPin, saved supervisorref.SupervisorRef, probe savedPrivateProbe) (*pueue.Client, error) {
	if err := CheckInfrastructureTarget(ctx, store, pin); err != nil {
		return nil, err
	}
	client, err := probe(ctx, pin.Root(), saved, r.Options, func(selection context.Context) (string, string, error) {
		if err := selection.Err(); err != nil {
			return "", "", err
		}
		client, daemon, available, err := bindingrecovery.AvailableSavedPair(pin.Root(), saved)
		if err != nil || available {
			return client, daemon, errors.Join(err, selection.Err())
		}
		return supervisorbinding.ResolveCompatiblePrivatePair(selection, r.Lookup)
	})
	if err != nil {
		return client, err
	}
	return client, CheckInfrastructureTarget(ctx, store, pin)
}

func (r ControlRuntime) probeAdmission(ctx context.Context, store *taskdir.Store, pin taskdir.RootPin) (*pueue.Client, error) {
	probe, err := privateadmission.ProbeWithLookup(ctx, r.Lookup, store, r.Options)
	if err != nil {
		return probe.Client, err
	}
	return probe.Client, CheckInfrastructureTarget(ctx, store, pin)
}

// ObserveAdmission reads the same canonical readiness used before submission.
// It never contacts the resident, repairs scheduling, or changes task evidence.
func (r ControlRuntime) ObserveAdmission(ctx context.Context, store *taskdir.Store) (privateadmission.AdmissionReadiness, error) {
	if ctx == nil || store == nil {
		return privateadmission.AdmissionNotReady, os.ErrInvalid
	}
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		return privateadmission.AdmissionNotReady, err
	}
	probe, err := privateadmission.ProbeWithLookup(ctx, r.Lookup, store, r.Options)
	if err != nil {
		return privateadmission.AdmissionNotReady, err
	}
	if err = errors.Join(probe.Client.Close(), CheckInfrastructureTarget(ctx, store, pin)); err != nil {
		return privateadmission.AdmissionNotReady, err
	}
	return probe.Readiness, nil
}
