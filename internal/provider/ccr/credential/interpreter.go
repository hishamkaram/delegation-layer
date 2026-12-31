package credential

import (
	"errors"
	"fmt"
	"io"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	clstream "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

const (
	credentialUnavailableExitCode    = 77
	RefusalAuthenticationUnavailable = "authentication-unavailable"
)

type credentialInterpreter struct {
	predicate.RecoveryInterpreter
	stream predicate.Interpreter
}

// newCredentialInterpreter binds a current CCR reference to Claude's current
// follow-up completion policy and its direct offline recovery sources.
func New(reference predicateref.PredicateRef, recoverySources ...predicateref.PredicateRef) (predicate.Interpreter, error) {
	return Wrap(clstream.NewFollowUpStreamInterpreterWithRecovery(reference, recoverySources...))
}

// newScopedCredentialInterpreter replays credential-aware CCR references
// sealed under Claude's scoped policy and strict wire. It is replay-only; the
// current follow-up references own their recovery.
func NewScoped(reference predicateref.PredicateRef) (predicate.Interpreter, error) {
	return Wrap(clstream.NewScopedStreamInterpreter(reference))
}

// newPreAttributionCredentialInterpreter replays credential-aware CCR
// references sealed under Claude's single-result completion policy. It is
// replay-only; the attributed current references own their recovery.
func NewPreAttribution(reference predicateref.PredicateRef) (predicate.Interpreter, error) {
	return Wrap(clstream.NewStreamInterpreter(reference))
}

// NewInteractive binds an interactive CCR reference to Claude's guidance policy.
func NewInteractive(reference predicateref.PredicateRef) (predicate.Interpreter, error) {
	return Wrap(clstream.NewGuidanceStreamInterpreter(reference))
}

func Wrap(stream predicate.Interpreter, err error) (predicate.Interpreter, error) {
	if err != nil {
		return nil, err
	}
	recovery, ok := stream.(predicate.RecoveryInterpreter)
	if !ok {
		return nil, errors.New("CCR stream interpreter does not support recovery")
	}
	return credentialInterpreter{RecoveryInterpreter: recovery, stream: stream}, nil
}

func (v credentialInterpreter) Evaluate(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	result, err := v.stream.Evaluate(input, raw, out)
	if err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	return classifyCredentialFailure(input, raw, result)
}

func (v credentialInterpreter) Recover(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	result, err := v.RecoveryInterpreter.Recover(input, raw, out)
	if err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	return classifyCredentialFailure(input, raw, result)
}

// credentialExit reports CCR's own refusal to start Claude. An interactive
// protocol that never completed is its consequence, not another cause.
func credentialExit(seal exitrecord.ProviderExitRecord) bool {
	return seal.InvocationState == exitrecord.InvocationStarted && seal.ExitCode == credentialUnavailableExitCode &&
		(seal.Error == "" || exectransport.IsInteractionFault(seal.Error))
}

func classifyCredentialFailure(input predicate.Input, raw predicate.Evidence, result taskinterpretation.Interpretation) (taskinterpretation.Interpretation, error) {
	if !credentialExit(input.Seal) || result.Verdict != task.VerdictRejected {
		return result, nil
	}
	var empty bool
	if err := raw.Read(predicate.Stdout, func(reader io.Reader) error {
		var first [1]byte
		_, err := io.ReadFull(reader, first[:])
		if errors.Is(err, io.EOF) {
			empty = true
			return nil
		}
		return err
	}); err != nil {
		return taskinterpretation.Interpretation{}, fmt.Errorf("read CCR credential-failure stdout: %w", err)
	}
	if !empty {
		return result, nil
	}
	return taskinterpretation.Interpretation{
		Verdict: task.VerdictRejected,
		Refusal: RefusalAuthenticationUnavailable,
		Usage:   result.Usage,
		Diagnostics: []outputdiagnostic.OutputDiagnostic{{
			Code:    RefusalAuthenticationUnavailable,
			Message: "Provider authentication was unavailable.",
		}},
	}, nil
}

var _ predicate.RecoveryInterpreter = credentialInterpreter{}
