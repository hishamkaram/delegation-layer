package hostoptions_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/hostoptions"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/hostfixture"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
)

func TestInfrastructurePreparationOptionsUseOnlySelectedContext(t *testing.T) {
	fixture := hostfixture.New(t)
	guard, wait := hostfixture.Inert()
	options, observation, err := hostoptions.Prepare(fixture.Origin, fixture.Artifacts, fixture.Selected, guard, wait, hostfixture.Callbacks())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(options.Environment, fixture.Selected.ControlEnvironment) || !slices.Equal(options.PrivateMaintenanceEnvironment, fixture.Selected.MaintenanceEnvironment) {
		t.Fatal("options did not use the request's selected environments")
	}
	if slices.Equal(options.Environment, fixture.Defaulted.ControlEnvironment) || slices.Equal(options.PrivateMaintenanceEnvironment, fixture.Defaulted.MaintenanceEnvironment) {
		t.Fatal("epoch default replaced selected context")
	}
	if options.ControlOwnerExecutable != fixture.Artifacts.Runner || !options.WaitForPendingClose || observation == nil || options.DaemonStartGuard != observation || options.DaemonWaitOwner == nil {
		t.Fatal("resident options lost accepted runner, observation, wait or pending-close policy")
	}
	requireDefaultInfrastructureCallbacks(t, options)
	if observation.Disposition() != (infradisposition.Disposition{}) {
		t.Fatal("options construction claimed readiness or Start")
	}
	fixture.Selected.ControlEnvironment[0], fixture.Selected.MaintenanceEnvironment[0] = "MUTATED=1", "MUTATED=2"
	if options.Environment[0] != "CONTROL=request-selected" || options.PrivateMaintenanceEnvironment[0] != "MAINTENANCE=request-selected" {
		t.Fatal("options retained caller-owned environment slices")
	}
}

func TestInfrastructurePreparationOptionsUseOnlySelectedClient(t *testing.T) {
	fixture := hostfixture.New(t)
	guard, wait := hostfixture.Inert()
	options, _, err := hostoptions.Prepare(fixture.Origin, fixture.Artifacts, fixture.Selected, guard, wait, hostfixture.Callbacks())
	if err != nil {
		t.Fatal(err)
	}
	if options.RuntimeClientExecutable != fixture.Selected.SupervisorExecutable || options.RuntimeClientExecutable == fixture.Defaulted.SupervisorExecutable {
		t.Fatal("options lost the request's accepted installed client")
	}
}

func TestInfrastructurePreparationOptionsRejectInvalidSelectedContext(t *testing.T) {
	fixture := hostfixture.New(t)
	guard, wait := hostfixture.Inert()
	for _, kind := range []string{"root", "root-id", "os", "control-nil", "maintenance-nil", "invalid-environment", "protocol"} {
		t.Run(kind, func(t *testing.T) {
			selected := invalidInfrastructureSelectedContext(fixture.Selected.Clone(), kind)
			options, observation, err := hostoptions.Prepare(fixture.Origin, fixture.Artifacts, selected, guard, wait, hostfixture.Callbacks())
			if !errors.Is(err, infraorigin.ErrIdentity) || observation != nil || options.ControlOwnerExecutable != "" || options.Environment != nil || options.PrivateMaintenanceEnvironment != nil || options.SuccessfulCleanupAuthorizer != nil {
				t.Fatalf("invalid selected %s reached options composition: %v", kind, err)
			}
			if strings.Contains(err.Error(), "private-value") {
				t.Fatal("invalid environment leaked context bytes")
			}
		})
	}
}

func invalidInfrastructureSelectedContext(selected infralaunch.LaunchContext, kind string) infralaunch.LaunchContext {
	switch kind {
	case "root":
		selected.Root = filepath.Dir(selected.Root)
	case "root-id":
		selected.RootID = strings.Repeat("e", 32)
	case "os":
		selected.OS = "darwin"
		if runtime.GOOS == "darwin" {
			selected.OS = "linux"
		}
	case "control-nil":
		selected.ControlEnvironment = nil
	case "maintenance-nil":
		selected.MaintenanceEnvironment = nil
	case "invalid-environment":
		selected.ControlEnvironment = []string{"private-value"}
	case "protocol":
		selected.Protocol = 0
	}
	return selected
}

func TestInfrastructurePreparationOptionsRequireOwnedPortsAndNamespace(t *testing.T) {
	fixture := hostfixture.New(t)
	guard, wait := hostfixture.Inert()
	for _, test := range []struct {
		name   string
		origin infraorigin.Origin
		guard  infrastructure.ResidentGuards
		wait   infrastructure.DaemonWaitOwner
		want   error
	}{
		{"missing guard", fixture.Origin, nil, wait, os.ErrInvalid},
		{"missing wait", fixture.Origin, guard, nil, os.ErrInvalid},
		{"invalid namespace", infraorigin.Origin{}, guard, wait, infraorigin.ErrIdentity},
	} {
		t.Run(test.name, func(t *testing.T) {
			options, observation, err := hostoptions.Prepare(test.origin, fixture.Artifacts, fixture.Selected, test.guard, test.wait, hostfixture.Callbacks())
			if !errors.Is(err, test.want) || observation != nil || options.DaemonStartGuard != nil || options.DaemonWaitOwner != nil || options.SuccessfulCleanupAuthorizer != nil {
				t.Fatalf("missing port/namespace reached options composition: %v", err)
			}
		})
	}
}

func TestInfrastructurePreparationOptionsForwardObservedCallbackAndWait(t *testing.T) {
	fixture := hostfixture.New(t)
	postStartFault, registrationFault := errors.New("guard post-callback fault"), errors.New("wait registration fault")
	guardCalls, callbackCalls, waitCalls := 0, 0, 0
	guard := hostfixture.Guard(func(ctx context.Context, root string, start func() error) error {
		guardCalls++
		if ctx != t.Context() || root != fixture.Origin.Root() {
			t.Fatal("host options replaced guard context or operation root")
		}
		if err := start(); err != nil {
			return err
		}
		return postStartFault
	})
	done := make(chan struct{})
	close(done)
	wait := hostfixture.Wait(func(root string, pid int, completion <-chan struct{}) error {
		waitCalls++
		if root != fixture.Origin.Root() || pid != 37 || completion != done {
			t.Fatal("host options replaced wait identity or completion handle")
		}
		return registrationFault
	})
	options, observation, err := hostoptions.Prepare(fixture.Origin, fixture.Artifacts, fixture.Selected, guard, wait, hostfixture.Callbacks())
	if err != nil {
		t.Fatal(err)
	}
	// This exercises the installed callback adapter, not an actual native Start.
	err = options.DaemonStartGuard.GuardDaemonStart(t.Context(), fixture.Origin.Root(), func() error { callbackCalls++; return nil })
	if !errors.Is(err, postStartFault) || callbackCalls != 1 || guardCalls != 1 {
		t.Fatalf("installed observation lost callback/guard result: %v", err)
	}
	if waitErr := options.DaemonWaitOwner.RegisterDaemonWait(fixture.Origin.Root(), 37, done); !errors.Is(waitErr, registrationFault) || waitCalls != 1 {
		t.Fatalf("installed wait owner changed registration result: %v", waitErr)
	}
	digest, err := fixture.Selected.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if observation.Disposition() != (infradisposition.Disposition{Kind: infradisposition.DispositionStarted, Context: infralaunch.LaunchContextReference{SHA256: digest}}) {
		t.Fatal("post-callback error erased the selected context's observed Start")
	}
}
