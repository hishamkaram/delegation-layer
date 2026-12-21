package doctor

import (
	"context"
	"time"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/selectedprofile"
)

func Inspect(ctx context.Context, c selectedprofile.Profile, response gatewayreply.Response) (gatewayreply.Response, error) {
	status, err := c.Client.Status(ctx, c.Directory)
	response.Credential = &status
	if err != nil {
		return response, err
	}
	local, err := c.Inspect(ctx)
	if err != nil {
		return response, err
	}
	response.Doctor = &gatewayreply.DoctorObservation{NativeRoot: local.DelegateRoot, RootContextMatches: true, WorkspaceFeature: true, ProviderAuthentication: "unknown", CheckedAt: time.Now().UTC()}
	workspaces, err := c.Client.ListWorkspaces(ctx, c.Directory)
	response.Workspaces = &workspaces
	return response, err
}
