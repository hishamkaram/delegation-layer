package capability

import (
	"context"
	"errors"
	"slices"

	connretry "github.com/hishamkaram/delegation-layer/internal/remote/connection"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/task/connectorfeature"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
)

// ResourceGuardCapability names support for invocation-local admission overrides.
const ResourceGuardCapability = "resource-guard-override"

var ErrResourceGuardUnsupported = errors.New("destination does not support resource-guard overrides; update the destination or omit the override")

// verifiedGuardSupport is an invocation-local capability observation, not
// admission authority. The coordinator rechecks its destination and policy
// before reuse; send-intent still controls whether an admitting transmission
// may occur. The destination remains the sole task admission authority.
type verifiedGuardSupport struct {
	destination protocol.Identity
	policy      resourceadmission.GuardPolicy
}

// Support caches capability checks for this invocation and destination only.
type Support struct {
	guardSupport   *verifiedGuardSupport
	silenceSupport *protocol.Identity
	budgetSupport  *protocol.Identity
}

func (c Support) verifyGuardSupport(ctx context.Context, peer connretry.Exchange, guards resourceadmission.GuardPolicy, destination protocol.Identity) (Support, error) {
	if guards == (resourceadmission.GuardPolicy{}) {
		return c, nil
	}
	if verified := c.guardSupport; verified != nil && verified.destination == destination && verified.policy == guards {
		return c, nil
	}
	response, err := peer.Call(ctx, protocol.Request{Version: protocol.ProtocolVersion, Operation: protocol.Hello, Root: destination.Root, Expected: &destination})
	if err != nil {
		return c, err
	}
	if !slices.Contains(response.Capabilities, ResourceGuardCapability) {
		return c, ErrResourceGuardUnsupported
	}
	c.guardSupport = &verifiedGuardSupport{destination: destination, policy: guards}
	return c, nil
}

func (c Support) verifySilenceSupport(ctx context.Context, peer connretry.Exchange, destination protocol.Identity, config taskrequest.TaskConfig) (Support, error) {
	duration, err := silencepolicy.ParseOutputSilenceTimeout(config.OutputSilenceTimeout)
	if err != nil {
		return c, err
	}
	if duration == 0 || c.silenceSupport != nil && *c.silenceSupport == destination {
		return c, nil
	}
	if err = Require(ctx, peer, destination, OutputSilenceCapability); err != nil {
		return c, err
	}
	c.silenceSupport = &destination
	return c, nil
}

func (c Support) Verify(ctx context.Context, peer connretry.Exchange, guards resourceadmission.GuardPolicy, destination protocol.Identity, config taskrequest.TaskConfig) (Support, error) {
	c, err := c.verifyBudgetSupport(ctx, peer, destination, config)
	if err != nil {
		return c, err
	}
	c, err = c.verifySilenceSupport(ctx, peer, destination, config)
	if err != nil {
		return c, err
	}
	return c.verifyGuardSupport(ctx, peer, guards, destination)
}

func (c Support) verifyBudgetSupport(ctx context.Context, peer connretry.Exchange, destination protocol.Identity, config taskrequest.TaskConfig) (Support, error) {
	if config.Budget != "unlimited" || c.budgetSupport != nil && *c.budgetSupport == destination {
		return c, nil
	}
	if err := Require(ctx, peer, destination, connectorfeature.ExecutionBudgetFeature); err != nil {
		return c, err
	}
	c.budgetSupport = &destination
	return c, nil
}
