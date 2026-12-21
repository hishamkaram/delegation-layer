package upgradedriver

import (
	"context"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradedriver/internal/policy"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorupgrade"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradefacts"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

// Reconcile only instructed repeats of this preparation or its pinned operation.
// Readiness loss, unknown birth or another refusal is never a retry permission.
func Step(t *testing.T, ctx context.Context, root, rootID string, run func(context.Context, ...string) (controlresponse.Envelope, int, error), operation string, phase infraupgrade.UpgradePhase, arguments ...string) supervisorupgrade.Response {
	t.Helper()
	ticker := time.NewTicker(PollCadence)
	defer ticker.Stop()
	result, err := driveColdUpgrade(ctx, rootID, operation, phase, func(callContext context.Context, attempt int) coldUpgradeCommandResult {
		response, code, commandErr := run(callContext, arguments...)
		return coldUpgradeCommandResult{
			arguments: arguments, response: response, code: code, err: commandErr,
			diagnostic: upgradefacts.Observe(root, rootID, response, attempt, code, commandErr),
		}
	}, ticker.C)
	if err != nil {
		upgradefacts.Log(t, root, result.lastResponse, arguments, result.attempts, result.totalAttempts)
		t.Fatalf("public cold upgrade stopped: %s", err)
	}
	return result.view
}

const (
	PollCadence                = 250 * time.Millisecond
	coldUpgradeDiagnosticLimit = 4
)

const errColdUpgradeCadenceClosed policy.DriverError = "test cadence closed"

type coldUpgradeCommandResult struct {
	arguments  []string
	response   controlresponse.Envelope
	code       int
	err        error
	diagnostic upgradefacts.Attempt
}

type coldUpgradeDriverResult struct {
	view          supervisorupgrade.Response
	lastResponse  controlresponse.Envelope
	operation     string
	attempts      []upgradefacts.Attempt
	totalAttempts int
}

// The caller owns the context and cadence. Only the public response decides
// progress; the passive owner-journal snapshot remains diagnostic evidence.
func driveColdUpgrade(ctx context.Context, root, operation string, phase infraupgrade.UpgradePhase, run func(context.Context, int) coldUpgradeCommandResult, ticks <-chan time.Time) (coldUpgradeDriverResult, error) {
	result := coldUpgradeDriverResult{operation: operation, attempts: make([]upgradefacts.Attempt, 0, coldUpgradeDiagnosticLimit)}
	for {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		result.totalAttempts++
		command := run(ctx, result.totalAttempts)
		result.lastResponse = command.response
		if len(result.attempts) == coldUpgradeDiagnosticLimit {
			copy(result.attempts, result.attempts[1:])
			result.attempts = result.attempts[:coldUpgradeDiagnosticLimit-1]
		}
		result.attempts = append(result.attempts, command.diagnostic)
		if err := ctx.Err(); err != nil {
			return result, err
		}
		view, repeat, decisionErr := policy.Decide(root, result.operation, phase, command.arguments, commandcapture.Of(command.response, command.code, command.err))
		if decisionErr != nil {
			return result, decisionErr
		}
		result.operation = view.OperationID
		if !repeat {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			result.view = view
			return result, nil
		}
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		case _, open := <-ticks:
			if !open {
				return result, errColdUpgradeCadenceClosed
			}
		}
	}
}
