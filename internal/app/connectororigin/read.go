package connectororigin

import (
	"context"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app/controlinput"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
)

func Read(ctx context.Context, path string, input io.Reader) (*taskorigin.GatewayOrigin, error) {
	var origin taskorigin.GatewayOrigin
	if err := controlinput.ReadJSON(ctx, path, input, &origin); err != nil {
		return nil, err
	}
	if err := taskorigin.ValidateGatewayOrigin(origin); err != nil {
		return nil, err
	}
	return &origin, nil
}
