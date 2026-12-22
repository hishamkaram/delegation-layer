package profileselection

import (
	"context"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/selectedprofile"
)

// Rebind is a same-schema installation switch. It never accepts policy
// removal, changes permissions, enrolls a device or migrates a profile.
func Rebind(ctx context.Context, profile selectedprofile.Profile, local deviceclient.LocalContextInfo, executable, gatewayID string) error {
	before, err := profile.Client.Status(ctx, profile.Directory)
	if err != nil {
		return err
	}
	if gatewayID == "" || before.GatewayID != gatewayID {
		return deviceclient.ErrConflict
	}
	if local.DelegateExecutable == executable {
		return nil
	}
	if before.IdentityInUse || before.DeviceID == "" || before.CredentialGeneration == 0 {
		return deviceclient.ErrEnrollment
	}
	_, err = selectInstallation(ctx, profile, local, executable, before)
	return err
}
