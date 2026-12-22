package options

import (
	"context"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/selectedprofile"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/servicectl"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/sdk"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Dependencies are selected command-edge resources, never global hooks.
// The caller owns the input streams and immutable Native catalog snapshot.
type Dependencies struct {
	Client             sdk.Client
	Executable         string
	Predicates         predicate.Registry
	Environment        []string
	Input              io.Reader
	OpenBrowser        func(context.Context, string) error
	RegisterProfile    func(context.Context, string, string) error
	Services           servicectl.ServiceFactory
	NativeInstallation nativeupgrade.NativeInstallation
	NativeMaintenance  nativeupgrade.NativeMaintenance
	GUIUpgrade         gatewayservice.GUIUpgradeControl
	GUIUpgradeObserver GUIUpgradeInvocationObserver
	GUIUpgradeProgress GUIUpgradeProgressObserver
	GUIUpgradeResume   GUIUpgradeResumeCurrentControl
	// RootContextGate can supply the runtime owner at the application boundary.
	// The default composes Native's existing bootstrap and closure authorities.
	RootContextGate taskdir.RootContextReconciliationGate
}

func (c Dependencies) Selected(profile string) selectedprofile.Profile {
	return selectedprofile.Profile{Client: c.Client, Predicates: c.Predicates, Directory: profile, RegisterProfile: c.RegisterProfile}
}

func (c Dependencies) ServiceSelection(profile string) servicectl.Selection {
	return servicectl.Selection{Profile: c.Selected(profile), Executable: c.Executable, Environment: c.Environment, Services: c.Services}
}
