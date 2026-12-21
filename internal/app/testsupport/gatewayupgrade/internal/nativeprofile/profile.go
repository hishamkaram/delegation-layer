package nativeprofile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	gatewaysdk "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/sdk"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Profile struct {
	directory, selected, originalExecutable string
	source                                  deviceclient.LocalContextInfo
	migrated, updated                       bool
}

func New(t *testing.T, ctx context.Context, root, base, bin string) *Profile {
	t.Helper()
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	observed, inspectErr := reader.InspectConnectorContext(ctx, "")
	if err = errors.Join(inspectErr, reader.Close()); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(root, "gateway")
	if err = os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	oldExecutable := filepath.Join(base, "old-keg", "delegate")
	if err = os.Mkdir(filepath.Dir(oldExecutable), 0o700); err != nil {
		t.Fatal(err)
	}
	// This old profile source is metadata only and is never executed. The
	// selected Native CLI and runner were built in place in the new keg.
	if err = os.WriteFile(oldExecutable, []byte("#!/bin/sh\nexit 64\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(oldExecutable); err != nil {
		t.Fatal(err)
	}
	return &Profile{
		directory: directory,
		source: deviceclient.LocalContextInfo{
			DelegateExecutable: oldExecutable, DelegateRoot: root, DelegateRootContext: observed.RootToken,
		},
		selected: filepath.Join(bin, "delegate"),
	}
}

func FromSource(directory, selected string, source deviceclient.LocalContextInfo) *Profile {
	return &Profile{directory: directory, selected: selected, source: source}
}

func (p *Profile) Directory() string                     { return p.directory }
func (p *Profile) Selected() string                      { return p.selected }
func (p *Profile) OriginalExecutable() string            { return p.originalExecutable }
func (p *Profile) Source() deviceclient.LocalContextInfo { return p.source }
func (p *Profile) Migrated() bool                        { return p.migrated }
func (p *Profile) Updated() bool                         { return p.updated }
func (p *Profile) SeedExecutable(executable string)      { p.source.DelegateExecutable = executable }
func (p *Profile) SelectExecutable(executable string)    { p.selected = executable }

func (p *Profile) check(ctx context.Context, directory string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if directory != p.directory {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func (p *Profile) ProfileMigrationSource(ctx context.Context, directory string) (deviceclient.LocalContextInfo, error) {
	if p.originalExecutable == "" {
		p.originalExecutable = p.source.DelegateExecutable
	}
	return p.source, p.check(ctx, directory)
}

func (p *Profile) LocalContext(ctx context.Context, directory string) (deviceclient.LocalContextInfo, error) {
	return p.source, p.check(ctx, directory)
}

func (p *Profile) PreviewProfileMigration(ctx context.Context, directory string) (deviceclient.ProfileMigrationPreview, error) {
	return deviceclient.ProfileMigrationPreview{FromVersion: 2, ToVersion: 4, GatewayID: "native-upgrade-fixture"}, p.check(ctx, directory)
}

func (p *Profile) RuntimeInactive(ctx context.Context, directory string) (bool, error) {
	return true, p.check(ctx, directory)
}

func (p *Profile) Status(ctx context.Context, directory string) (deviceclient.ConnectionStatus, error) {
	return deviceclient.ConnectionStatus{GatewayID: "native-upgrade-fixture", GatewayURL: "https://gateway.invalid", DeviceID: "native-upgrade-device", OwnerPrincipal: "native-upgrade-owner", CredentialGeneration: 1, CredentialState: "active"}, p.check(ctx, directory)
}

func (p *Profile) MigrateProfile(ctx context.Context, options deviceclient.ProfileMigrationOptions) (deviceclient.ProfileMigrationPreview, error) {
	if err := p.check(ctx, options.ProfileDirectory); err != nil {
		return deviceclient.ProfileMigrationPreview{}, err
	}
	if !options.AcceptExecutionPolicyRemoval {
		return deviceclient.ProfileMigrationPreview{}, deviceclient.ErrMigrationAcceptanceRequired
	}
	p.migrated = true
	return deviceclient.ProfileMigrationPreview{FromVersion: 2, ToVersion: 4, GatewayID: "native-upgrade-fixture"}, nil
}

func (p *Profile) UpdateInstallationSelection(ctx context.Context, directory string, expected, selected deviceclient.InstallationSelection) error {
	if err := p.check(ctx, directory); err != nil {
		return err
	}
	if !p.migrated || expected != p.source.InstallationSelection() || selected.DelegateExecutable != p.selected || selected.DelegateRoot != expected.DelegateRoot || selected.DelegateRootContext != expected.DelegateRootContext {
		return task.ErrRequestConflict
	}
	p.source.DelegateExecutable, p.updated = selected.DelegateExecutable, true
	return nil
}

var errGatewayUpgradeUnusedSDK = errors.New("unexpected SDK operation in Native Gateway upgrade fixture")

func (*Profile) GetAccessPolicy(context.Context, string) (deviceclient.AccessPolicy, error) {
	return deviceclient.AccessPolicy{}, errGatewayUpgradeUnusedSDK
}

func (*Profile) UpdateAccessPolicy(context.Context, string, uint64, deviceclient.AccessMode) (deviceclient.AccessPolicy, error) {
	return deviceclient.AccessPolicy{}, errGatewayUpgradeUnusedSDK
}

func (*Profile) Connect(context.Context, deviceclient.ConnectOptions) (deviceclient.ConnectionStatus, error) {
	return deviceclient.ConnectionStatus{}, errGatewayUpgradeUnusedSDK
}

func (*Profile) ListWorkspaces(context.Context, string) ([]deviceclient.Workspace, error) {
	return nil, errGatewayUpgradeUnusedSDK
}

func (*Profile) AllowWorkspace(context.Context, string, deviceclient.WorkspaceApproval) (deviceclient.Workspace, error) {
	return deviceclient.Workspace{}, errGatewayUpgradeUnusedSDK
}

func (*Profile) UpdateWorkspace(context.Context, string, string, uint64, deviceclient.WorkspaceUpdate) (deviceclient.Workspace, error) {
	return deviceclient.Workspace{}, errGatewayUpgradeUnusedSDK
}

func (*Profile) RemoveWorkspace(context.Context, string, string, uint64) (deviceclient.Workspace, error) {
	return deviceclient.Workspace{}, errGatewayUpgradeUnusedSDK
}

func (*Profile) OpenRuntime(context.Context, string) (gatewaysdk.Runtime, error) {
	return nil, errGatewayUpgradeUnusedSDK
}

func (*Profile) RevokeDevice(context.Context, string, func(context.Context, deviceclient.Challenge) error) error {
	return errGatewayUpgradeUnusedSDK
}
