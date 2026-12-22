package client

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/exchange"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerrpc"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerwire"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ProbeBoundUpgrade is a passive authenticated V5 handshake at exactly expected.
// It neither refreshes an owner nor interprets transport failure as old support.
func ProbeBoundUpgrade(ctx context.Context, store *taskdir.ReadOnlyStore, expected infrastartup.StartupReference) (infraupgrade.UpgradePreflight, error) {
	request, pin, err := boundUpgradeRequest(ctx, store, expected, infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeStatus})
	if err != nil {
		return infraupgrade.UpgradePreflight{}, infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientHandshake, infraupgrade.UpgradeClientRecords, false, err)
	}
	reply, err := ownerrpc.Upgrade(ctx, store, pin, request, infraupgrade.UpgradeClientHandshake)
	if reply == (ownerframe.OwnerUpgradeReply{}) {
		return infraupgrade.UpgradePreflight{}, err
	}
	return reply.Outcome.Preflight, errors.Join(err, exchange.UpgradeCause(reply.Outcome.Condition))
}

// RequestBoundUpgrade authenticates passed V5 status before one mutation. Neither
// an uncertain write nor a failed exchange is retried, refreshed or downgraded.
func RequestBoundUpgrade(ctx context.Context, store *taskdir.ReadOnlyStore, expected infrastartup.StartupReference, selection infraupgrade.UpgradeRequest) (infraupgrade.UpgradeOutcome, error) {
	if selection.Action.Passive() {
		return infraupgrade.UpgradeOutcome{}, infraorigin.ErrIdentity
	}
	request, pin, err := boundUpgradeRequest(ctx, store, expected, selection)
	if err != nil {
		return infraupgrade.UpgradeOutcome{}, infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientRecords, false, err)
	}
	status := request
	status.Request = infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeStatus, Context: request.Request.Context}
	if selection.Action.Coordination() {
		status.Request.Action = infraupgrade.UpgradeCapabilities
	}
	handshake, err := ownerrpc.Upgrade(ctx, store, pin, status, infraupgrade.UpgradeClientHandshake)
	if err != nil || handshake == (ownerframe.OwnerUpgradeReply{}) {
		return infraupgrade.UpgradeOutcome{}, err
	}
	if handshake.Outcome.Condition != infraupgrade.UpgradeOK || handshake.Outcome.Preflight.State != infraupgrade.UpgradePreflightPassed {
		return handshake.Outcome, exchange.UpgradeCause(handshake.Outcome.Condition)
	}
	reply, err := ownerrpc.Upgrade(ctx, store, pin, request, infraupgrade.UpgradeClientMutation)
	if reply == (ownerframe.OwnerUpgradeReply{}) {
		return infraupgrade.UpgradeOutcome{}, err
	}
	return reply.Outcome, err
}

func boundUpgradeRequest(ctx context.Context, store *taskdir.ReadOnlyStore, expected infrastartup.StartupReference, selection infraupgrade.UpgradeRequest) (ownerframe.OwnerUpgradeRequest, taskdir.RootPin, error) {
	if err := expected.Validate(); err != nil {
		return ownerframe.OwnerUpgradeRequest{}, taskdir.RootPin{}, err
	}
	legacy, pin, err := ownerrpc.Select(ctx, store, ownerframe.OwnerStatus, expected)
	if err != nil {
		return ownerframe.OwnerUpgradeRequest{}, pin, err
	}
	if selection.Context == (infralaunch.LaunchContextReference{}) {
		intent, readErr := ownerrpc.Intent(ctx, store, pin, expected)
		if readErr != nil {
			return ownerframe.OwnerUpgradeRequest{}, pin, readErr
		}
		selection.Context = intent.Inputs.Context
	}
	request := ownerframe.OwnerUpgradeRequest{
		Protocol: ownerwire.UpgradeProtocol, RootID: legacy.RootID, Owner: legacy.Owner,
		PublicationSHA256: legacy.PublicationSHA256, Client: legacy.Client, Deadline: legacy.Deadline, Request: selection,
	}
	return request, pin, request.Validate()
}
