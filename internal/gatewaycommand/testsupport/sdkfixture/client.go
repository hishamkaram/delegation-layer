package sdkfixture

import (
	"context"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/sdk"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

type Client struct {
	sdk.Installed
	ConnectCalls   int
	Options        deviceclient.ConnectOptions
	Challenge      bool
	Local          deviceclient.LocalContextInfo
	Approval       deviceclient.WorkspaceApproval
	AllowCalls     int
	Workspaces     []deviceclient.Workspace
	Update         deviceclient.WorkspaceUpdate
	UpdateRevision uint64
}

func (c *Client) Connect(ctx context.Context, o deviceclient.ConnectOptions) (deviceclient.ConnectionStatus, error) {
	c.ConnectCalls++
	c.Options = o
	c.Local = deviceclient.LocalContextInfo{DelegateRoot: o.DelegateRoot, DelegateRootContext: o.DelegateRootContext, DelegateExecutable: o.DelegateExecutable}
	if c.Challenge {
		if err := o.PresentChallenge(ctx, deviceclient.Challenge{VerificationURI: "https://issuer.example/activate", VerificationURIComplete: "https://issuer.example/activate?user_code=PRIVATE-COMPLETE", UserCode: "USER-CODE", ExpiresAt: time.Now().Add(time.Minute)}); err != nil {
			return deviceclient.ConnectionStatus{}, err
		}
	}
	return deviceclient.ConnectionStatus{CredentialState: "valid"}, nil
}

func (c *Client) LocalContext(context.Context, string) (deviceclient.LocalContextInfo, error) {
	local := c.Local
	if local.DelegateExecutable == "" {
		var err error
		local.DelegateExecutable, err = verifiedexec.LocatePath("/usr/bin/true")
		return local, err
	}
	return local, nil
}

func (c *Client) ProfileMigrationSource(ctx context.Context, directory string) (deviceclient.LocalContextInfo, error) {
	return c.LocalContext(ctx, directory)
}

func (c *Client) AllowWorkspace(_ context.Context, _ string, a deviceclient.WorkspaceApproval) (deviceclient.Workspace, error) {
	c.Approval = a
	c.AllowCalls++
	return deviceclient.Workspace{ID: strings.Repeat("a", 32), Alias: a.Alias, Directory: a.Directory, Revision: 1, Enabled: true}, nil
}

func (c *Client) ListWorkspaces(context.Context, string) ([]deviceclient.Workspace, error) {
	return c.Workspaces, nil
}

func (c *Client) UpdateWorkspace(_ context.Context, _ string, id string, revision uint64, update deviceclient.WorkspaceUpdate) (deviceclient.Workspace, error) {
	c.Update, c.UpdateRevision = update, revision
	return deviceclient.Workspace{ID: id, Revision: revision + 1, Enabled: true}, nil
}
