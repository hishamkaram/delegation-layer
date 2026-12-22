package profileselection

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/selectedprofile"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
)

func Commit(ctx context.Context, profile selectedprofile.Profile, local deviceclient.LocalContextInfo, executable string, before deviceclient.ConnectionStatus, progress *gatewayreply.UpgradeObservation, response *gatewayreply.Response) error {
	progress.Phase = "profile_migration"
	migrated, err := profile.Client.MigrateProfile(ctx, deviceclient.ProfileMigrationOptions{ProfileDirectory: profile.Directory, AcceptExecutionPolicyRemoval: true})
	progress.Profile = migrated
	if err != nil {
		return err
	}
	progress.Phase = "installation_selection"
	after, err := selectInstallation(ctx, profile, local, executable, before)
	if after != nil {
		response.Credential = after
	}
	if err != nil {
		return err
	}
	progress.DeviceIdentityPreserved = true
	return nil
}

func sameCredentialIdentity(a, b deviceclient.ConnectionStatus) bool {
	return a.GatewayID == b.GatewayID && a.GatewayURL == b.GatewayURL && a.DeviceID == b.DeviceID && a.OwnerPrincipal == b.OwnerPrincipal && a.CredentialGeneration == b.CredentialGeneration && a.CertificateExpiresAt.Equal(b.CertificateExpiresAt)
}

func selectInstallation(ctx context.Context, profile selectedprofile.Profile, local deviceclient.LocalContextInfo, executable string, before deviceclient.ConnectionStatus) (*deviceclient.ConnectionStatus, error) {
	expected := local.InstallationSelection()
	selected := expected
	selected.DelegateExecutable = executable
	if err := profile.Client.UpdateInstallationSelection(ctx, profile.Directory, expected, selected); err != nil {
		return nil, err
	}
	after, err := profile.Client.Status(ctx, profile.Directory)
	if err != nil {
		return &after, err
	}
	if after.IdentityInUse || !sameCredentialIdentity(before, after) {
		return &after, deviceclient.ErrConflict
	}
	return &after, nil
}
