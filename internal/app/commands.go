package app

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	connectorargs "github.com/hishamkaram/delegation-layer/internal/app/commandparser/connector"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
)

func failed(response controlresponse.Envelope, err error, code int) commandResult {
	return commandOutcome(commandfailure.Result(response, err, code))
}

const defaultPublisher = "delegate"

type commandResult struct {
	response        controlresponse.Envelope
	code            int
	err             error
	connectorOutput connectorview.Policy
}

// commandOutcome binds a feature's public observation and exit status to
// the invocation. Connector output policy remains private to its own caller.
func commandOutcome(envelope controlresponse.Envelope, code int, err error) commandResult {
	return commandResult{response: envelope, code: code, err: err}
}

// Remote commands share the ordinary command implementations while retaining
// this dedicated control process's finite operation lifetime.

func runCommandContext(ctx context.Context, a Arguments, deps Dependencies) (result commandResult) {
	defer func() { classifyGuardedTaskFailure(a, &result) }()
	if connectorargs.UsesControl(a.Values) {
		if a.Command != "result" || a.Connector.HasGuards() {
			defer func() { connectorfailure.Scrub(&result.response, result.code, result.err) }()
		}
		timeout := a.Connector.ControlTimeout
		if timeout <= 0 {
			return failed(controlresponse.New(a.Command), errors.New("connector control timeout must be finite and positive"), 2)
		}
		operationContext, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		ctx = operationContext
	}
	if err := loadConnectorOrigin(ctx, &a, deps); err != nil {
		return failed(controlresponse.New(a.Command), err, 2)
	}
	switch a.Command {
	case "context", "resolve", "result", "origin":
		return connectorCommandContext(ctx, a, deps)
	case "dispatch":
		return dispatchContext(ctx, a, deps)
	case "status":
		if a.Connector.ExpectedRoot != "" {
			return connectorCommandContext(ctx, a, deps)
		}
		return statusContext(ctx, a, deps)
	case "collect":
		return collectContext(ctx, a, deps.storeDependencies())
	case "cancel":
		return cancelContext(ctx, a, deps)
	case "events", "logs":
		if a.Connector.ExpectedRoot != "" {
			return connectorCommandContext(ctx, a, deps)
		}
		return runUnguardedInteractionRead(ctx, a, deps.storeDependencies())
	case "reply", "steer":
		return interactionCommandContext(ctx, a, deps.storeDependencies())
	default:
		return failed(controlresponse.New(a.Command), remoteprotocol.ErrProtocol, 2)
	}
}

func runUnguardedInteractionRead(ctx context.Context, a Arguments, deps storeDependencies) commandResult {
	if a.Command == "logs" {
		return logsContext(ctx, a, deps)
	}
	return interactionCommandContext(ctx, a, deps)
}
