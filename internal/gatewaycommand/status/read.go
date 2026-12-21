package status

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/selectedprofile"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"
)

func Read(ctx context.Context, profile selectedprofile.Profile, response gatewayreply.Response) (gatewayreply.Response, error) {
	status, err := profile.Client.Status(ctx, profile.Directory)
	response.Credential = &status
	if err != nil {
		return response, err
	}
	_, err = profile.Inspect(ctx)
	return response, err
}
