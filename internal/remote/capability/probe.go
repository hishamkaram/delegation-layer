package capability

import (
	"context"
	"errors"
	"fmt"
	"slices"

	connretry "github.com/hishamkaram/delegation-layer/internal/remote/connection"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
)

// Require observes endpoint support without promoting readiness to
// admission authority. Passive tools do not require a serving resident.
func Require(ctx context.Context, peer connretry.Exchange, destination protocol.Identity, capability string) error {
	response, err := peer.Call(ctx, protocol.Request{Version: protocol.ProtocolVersion, Operation: protocol.Hello, Root: destination.Root, Expected: &destination})
	if err != nil {
		var operation *connretry.OperationError
		if !errors.As(err, &operation) || operation.Code != "resident_not_ready" {
			return err
		}
	}
	if !slices.Contains(response.Capabilities, capability) {
		return fmt.Errorf("%w: %s", ErrCapabilityUnsupported, capability)
	}
	return nil
}
