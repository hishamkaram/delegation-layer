package installation

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/internal/foregroundstop"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/profilepath"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/profileselection"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/rootcontext"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/managerstate"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/profilelock"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Snapshot records the service policy and profile binding, never credentials,
// access tokens, authentication challenges or an inherited environment.
type Snapshot struct {
	Active    bool   `json:"active"`
	Managed   bool   `json:"managed"`
	Profile   string `json:"profile,omitempty"`
	PATH      string `json:"path,omitempty"`
	Root      string `json:"root,omitempty"`
	Previous  string `json:"previous,omitempty"`
	GatewayID string `json:"gateway_id,omitempty"`
}

func (s Snapshot) LoginArgs(root, operation string) []string {
	if !s.Active || s.Managed || s.Profile == "" || s.Root != root || operation == "" {
		return nil
	}
	return input.ServeArgs(root, s.Profile, operation)
}

func locate(root, profile, previousExecutable string) (Snapshot, error) {
	directory, err := profilepath.Directory(root, profile)
	if err != nil {
		return Snapshot{}, err
	}
	if _, err = os.Lstat(directory); err != nil {
		if profile == "" && errors.Is(err, os.ErrNotExist) {
			return Snapshot{}, nil
		}
		return Snapshot{}, err
	}
	return Snapshot{Profile: directory, Root: root, Previous: previousExecutable}, nil
}

// CheckOffer checks the same default or registered profile as Inspect, without
// taking the startup lock or capturing restart intent before acceptance.
func CheckOffer(ctx context.Context, root, profile, previousExecutable string, deps options.Dependencies) error {
	s, err := locate(root, profile, previousExecutable)
	if err != nil || s.Profile == "" {
		return err
	}
	return s.CheckSource(ctx, deps, previousExecutable)
}

func Inspect(ctx context.Context, root, profile, previousExecutable string, deps options.Dependencies) (Snapshot, error) {
	s, err := locate(root, profile, previousExecutable)
	if err != nil || s.Profile == "" {
		return s, err
	}
	directory := s.Profile
	if err = profilelock.WithProfileLock(ctx, directory, func() error {
		source, checkErr := s.source(ctx, deps, previousExecutable)
		if checkErr != nil {
			return checkErr
		}
		s.Previous = source.DelegateExecutable
		preview, checkErr := deps.Client.PreviewProfileMigration(ctx, directory)
		if checkErr != nil {
			return checkErr
		}
		if preview.ExecutionPolicies > 0 {
			return deviceclient.ErrMigrationAcceptanceRequired
		}
		if preview.FromVersion != preview.ToVersion {
			return deviceclient.ErrMigrationRequired
		}
		s.GatewayID = preview.GatewayID
		inactive, checkErr := deps.Client.RuntimeInactive(ctx, directory)
		s.Active = !inactive
		return checkErr
	}); err != nil {
		return Snapshot{}, err
	}
	manager, err := deps.ServiceSelection(directory).Native(s.Previous)
	if err != nil {
		return Snapshot{}, err
	}
	return s.captureService(ctx, manager)
}

func (s Snapshot) captureService(ctx context.Context, manager *gatewayservice.Manager) (Snapshot, error) {
	path, installed, err := manager.RuntimePATH(ctx)
	if err != nil || !installed {
		return s, err
	}
	status, err := manager.Status(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	if !status.Installed {
		return Snapshot{}, servicefault.ErrServiceChanged
	}
	s.PATH = path
	s.Managed = status.State == managerstate.StateRunning || status.State == managerstate.StateRegistered
	return s, nil
}

// RootChangedError distinguishes a failed native identity check from other
// SDK conflicts. Keep the conflict classification for existing callers.
type RootChangedError struct{}

func (RootChangedError) Error() string { return "Gateway root identity changed" }

func (RootChangedError) DurabilityVerdict() {}

func (RootChangedError) Is(target error) bool {
	return target == deviceclient.ErrConflict || target == taskfault.ErrIdentityMismatch
}

// RootFailure reports a local identity refusal without losing an independent
// fault from another participant, record publication or cleanup.
func RootFailure(err error) (changed, additional bool) {
	if !prooferr.DecisionIs(err, RootChangedError{}) {
		return false, false
	}
	only := prooferr.AllErrorCauses(err, func(cause error) bool {
		return prooferr.ExactCause(cause, RootChangedError{}) || prooferr.ExactCause(cause, taskfault.ErrIdentityMismatch)
	})
	return true, !only
}

// CheckSource passively checks the saved handoff. A successful observation
// cannot authorize a rebind, which repeats the check under the profile lock.
func (s Snapshot) CheckSource(ctx context.Context, deps options.Dependencies, target string) error {
	_, err := s.source(ctx, deps, target)
	return err
}

// Recheck the saved SDK source against the real root. The root token stays
// inside the profile owner, including across interrupted handoffs.
func (s Snapshot) source(ctx context.Context, deps options.Dependencies, target string) (deviceclient.LocalContextInfo, error) {
	local, err := deps.Client.ProfileMigrationSource(ctx, s.Profile)
	if err != nil {
		return local, err
	}
	if local.DelegateRoot != s.Root {
		return local, RootChangedError{}
	}
	if local.DelegateExecutable != s.Previous && local.DelegateExecutable != target {
		return local, deviceclient.ErrConflict
	}
	root, observed, err := rootcontext.Inspect(ctx, s.Root, deps.Predicates, false)
	if err != nil {
		if prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch) {
			return local, prooferr.Classify(RootChangedError{}, err)
		}
		return local, err
	}
	if root != local.DelegateRoot || observed.RootToken != local.DelegateRootContext {
		return local, RootChangedError{}
	}
	return local, nil
}

// PreserveOrigin uses the saved profile as the authority before a supervisor
// has ever been started. The SDK token never leaves this owner.
func (s Snapshot) PreserveOrigin(parent context.Context, deps options.Dependencies) error {
	ctx, cancel := context.WithTimeout(parent, time.Minute)
	defer cancel()
	return profilelock.WithProfileLock(ctx, s.Profile, func() error {
		local, err := s.source(ctx, deps, s.Previous)
		if err != nil {
			return err
		}
		store, err := taskdir.OpenExistingStoreMetadataContext(ctx, s.Root, deps.Predicates)
		if err != nil {
			return err
		}
		return errors.Join(store.PreserveUpgradeOriginContext(ctx, local.DelegateRootContext), store.Close())
	})
}

// The foreground owner observes the same pending decision and releases the
// SDK runtime. A manager label alone cannot prove the identity lease is free.
func Pause(ctx context.Context, s Snapshot, deps options.Dependencies) error {
	if s.Profile == "" {
		return nil
	}
	return profilelock.WithProfileLock(ctx, s.Profile, func() error {
		if err := s.CheckSource(ctx, deps, s.Previous); err != nil {
			return err
		}
		return s.waitRuntime(ctx, deps, false)
	})
}

func Resume(ctx context.Context, s Snapshot, executable string, deps options.Dependencies) error {
	return s.restore(ctx, executable, deps, false)
}

// PrepareLogin leaves a manual launch to the login session owner.
func PrepareLogin(ctx context.Context, s Snapshot, executable string, deps options.Dependencies) error {
	return s.restore(ctx, executable, deps, true)
}

func (s Snapshot) restore(ctx context.Context, executable string, deps options.Dependencies, login bool) error {
	if s.Profile == "" {
		return nil
	}
	manager, err := deps.ServiceSelection(s.Profile).Native(s.Previous)
	if err != nil {
		return err
	}
	registered, err := manager.Rebind(ctx, s.PATH, executable, s.Active && s.Managed, func() error {
		source, checkErr := s.source(ctx, deps, executable)
		if checkErr != nil {
			return checkErr
		}
		return profileselection.Rebind(ctx, deps.Selected(s.Profile), source, executable, s.GatewayID)
	})
	if err != nil || !s.Active || (s.Managed && !registered) || (login && !s.Managed) {
		return err
	}
	if err = s.waitRuntime(ctx, deps, true); err != nil || !s.Managed {
		return err
	}
	return manager.ConfirmRebind(ctx, s.PATH, executable)
}

func ShouldResume(ctx context.Context, s Snapshot, deps options.Dependencies) (bool, error) {
	if !s.Active || s.Managed || s.Profile == "" {
		return false, nil
	}
	// The owner records Ctrl-C before releasing the SDK identity. Observe
	// release first so a concurrent stop always precedes our final check.
	inactive, err := deps.Client.RuntimeInactive(ctx, s.Profile)
	if err != nil || !inactive {
		return false, err
	}
	stopped, err := foregroundstop.Requested(s.Root, s.Profile)
	return !stopped && err == nil, err
}

func (s Snapshot) waitRuntime(ctx context.Context, deps options.Dependencies, active bool) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		inactive, err := deps.Client.RuntimeInactive(ctx, s.Profile)
		if err != nil {
			return err
		}
		if inactive != active {
			return nil
		}
		if active && !s.Managed {
			if stopped, stopErr := foregroundstop.Requested(s.Root, s.Profile); stopErr != nil || stopped {
				return stopErr
			}
		}
		select {
		case <-ctx.Done():
			return errors.Join(servicefault.ErrPending, ctx.Err())
		case <-ticker.C:
		}
	}
}
