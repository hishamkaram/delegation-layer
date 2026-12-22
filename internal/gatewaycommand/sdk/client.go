package sdk

import (
	"context"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
)

// Client is the command consumer's SDK boundary. Native root/workspace
// inspection is deliberately outside this network/profile owner.
type Client interface {
	GetAccessPolicy(context.Context, string) (deviceclient.AccessPolicy, error)
	UpdateAccessPolicy(context.Context, string, uint64, deviceclient.AccessMode) (deviceclient.AccessPolicy, error)
	Connect(context.Context, deviceclient.ConnectOptions) (deviceclient.ConnectionStatus, error)
	Status(context.Context, string) (deviceclient.ConnectionStatus, error)
	LocalContext(context.Context, string) (deviceclient.LocalContextInfo, error)
	ProfileMigrationSource(context.Context, string) (deviceclient.LocalContextInfo, error)
	PreviewProfileMigration(context.Context, string) (deviceclient.ProfileMigrationPreview, error)
	MigrateProfile(context.Context, deviceclient.ProfileMigrationOptions) (deviceclient.ProfileMigrationPreview, error)
	UpdateInstallationSelection(context.Context, string, deviceclient.InstallationSelection, deviceclient.InstallationSelection) error
	ListWorkspaces(context.Context, string) ([]deviceclient.Workspace, error)
	AllowWorkspace(context.Context, string, deviceclient.WorkspaceApproval) (deviceclient.Workspace, error)
	UpdateWorkspace(context.Context, string, string, uint64, deviceclient.WorkspaceUpdate) (deviceclient.Workspace, error)
	RemoveWorkspace(context.Context, string, string, uint64) (deviceclient.Workspace, error)
	RuntimeInactive(context.Context, string) (bool, error)
	OpenRuntime(context.Context, string) (Runtime, error)
	RevokeDevice(context.Context, string, func(context.Context, deviceclient.Challenge) error) error
}

// Runtime owns connector connectivity and joins its CLI requests on Close.
// It never owns provider task lifetime or accepted outcomes.
type Runtime interface {
	Serve(context.Context) error
	Close() error
}

type Installed struct{}

func (Installed) GetAccessPolicy(ctx context.Context, p string) (deviceclient.AccessPolicy, error) {
	return deviceclient.GetAccessPolicy(ctx, p)
}

func (Installed) UpdateAccessPolicy(ctx context.Context, p string, revision uint64, mode deviceclient.AccessMode) (deviceclient.AccessPolicy, error) {
	return deviceclient.UpdateAccessPolicy(ctx, p, revision, mode)
}

func (Installed) Connect(ctx context.Context, o deviceclient.ConnectOptions) (deviceclient.ConnectionStatus, error) {
	return deviceclient.Connect(ctx, o)
}

func (Installed) Status(ctx context.Context, p string) (deviceclient.ConnectionStatus, error) {
	return deviceclient.Status(ctx, p)
}

func (Installed) LocalContext(ctx context.Context, p string) (deviceclient.LocalContextInfo, error) {
	return deviceclient.LocalContext(ctx, p)
}

func (Installed) ProfileMigrationSource(ctx context.Context, p string) (deviceclient.LocalContextInfo, error) {
	return deviceclient.ProfileMigrationSource(ctx, p)
}

func (Installed) PreviewProfileMigration(ctx context.Context, p string) (deviceclient.ProfileMigrationPreview, error) {
	return deviceclient.PreviewProfileMigration(ctx, p)
}

func (Installed) MigrateProfile(ctx context.Context, o deviceclient.ProfileMigrationOptions) (deviceclient.ProfileMigrationPreview, error) {
	return deviceclient.MigrateProfile(ctx, o)
}

func (Installed) UpdateInstallationSelection(ctx context.Context, p string, expected, selected deviceclient.InstallationSelection) error {
	return deviceclient.UpdateInstallationSelection(ctx, p, expected, selected)
}

func (Installed) ListWorkspaces(ctx context.Context, p string) ([]deviceclient.Workspace, error) {
	return deviceclient.ListWorkspaces(ctx, p)
}

func (Installed) AllowWorkspace(ctx context.Context, p string, a deviceclient.WorkspaceApproval) (deviceclient.Workspace, error) {
	return deviceclient.AllowWorkspace(ctx, p, a)
}

func (Installed) UpdateWorkspace(ctx context.Context, p, id string, r uint64, u deviceclient.WorkspaceUpdate) (deviceclient.Workspace, error) {
	return deviceclient.UpdateWorkspace(ctx, p, id, r, u)
}

func (Installed) RemoveWorkspace(ctx context.Context, p, id string, r uint64) (deviceclient.Workspace, error) {
	return deviceclient.RemoveWorkspace(ctx, p, id, r)
}

func (Installed) RuntimeInactive(ctx context.Context, p string) (bool, error) {
	return deviceclient.RuntimeInactive(ctx, p)
}

func (Installed) OpenRuntime(ctx context.Context, p string) (Runtime, error) {
	runtime, err := deviceclient.OpenRuntime(ctx, p)
	// Preserve absence before widening the SDK pointer to the runtime interface.
	if runtime == nil {
		return nil, err
	}
	return runtime, err
}

func (Installed) RevokeDevice(ctx context.Context, p string, present func(context.Context, deviceclient.Challenge) error) error {
	return deviceclient.RevokeDevice(ctx, p, present)
}
