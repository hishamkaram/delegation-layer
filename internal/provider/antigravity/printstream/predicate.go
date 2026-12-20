package printstream

import (
	"errors"
	"fmt"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	printcontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/contract"
	printidentity "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/identity"
	printenv "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/internal/envelope"
	printparser "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/internal/parser"
	printtimeout "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/internal/timeout"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

const (
	refusalInvalidOutput             = "invalid-output"
	refusalIdentityMismatch          = "identity-mismatch"
	refusalIncompleteOutput          = "incomplete-output"
	refusalProviderFailed            = "provider-failed"
	refusalAuthenticationUnavailable = "authentication-unavailable"
)

type printInterpreter struct {
	mode                        string
	classifyErrorBeforeIdentity bool
	classifyAuthentication      bool
}

// NewPrintInterpreter returns the immutable agy print-envelope interpreter.
func NewPrintInterpreter() predicate.Interpreter {
	return printInterpreter{mode: config.ModeWorkspaceWrite}
}

// NewCurrentPrintInterpreter classifies the exact structured authentication
// envelope before requiring a conversation UUID. The legacy constructor and
// the historical current constructor remain available for replay.
func NewCurrentPrintInterpreter() predicate.Interpreter {
	return NewCurrentPrintInterpreterForMode(config.ModeWorkspaceWrite)
}

// NewCurrentPrintInterpreterForMode binds the current envelope rules to the
// requested containment mode so a read-only result cannot satisfy a write
// profile and vice versa.
func NewCurrentPrintInterpreterForMode(mode string) predicate.Interpreter {
	return printInterpreter{mode: mode, classifyErrorBeforeIdentity: true, classifyAuthentication: true}
}

func NewHistoricalCurrentPrintInterpreter() predicate.Interpreter {
	return NewHistoricalCurrentPrintInterpreterForMode(config.ModeWorkspaceWrite)
}

func NewHistoricalCurrentPrintInterpreterForMode(mode string) predicate.Interpreter {
	return printInterpreter{mode: mode, classifyErrorBeforeIdentity: true}
}

func (v printInterpreter) Reference() predicateref.PredicateRef {
	mode := v.mode
	if mode == "" {
		mode = config.ModeWorkspaceWrite
	}
	if v.classifyErrorBeforeIdentity {
		if v.classifyAuthentication {
			return predicateref.PredicateRef{Adapter: config.ProviderAntigravityPrint, Mode: mode, Version: "1.2.2-auth3", SHA256: taskdigest.ComputeSHA256([]byte(printcontract.CurrentAuthPrintContract))}
		}
		return predicateref.PredicateRef{Adapter: config.ProviderAntigravityPrint, Mode: mode, Version: "1.2.2-auth2", SHA256: taskdigest.ComputeSHA256([]byte(printcontract.CurrentPrintContract))}
	}
	return predicateref.PredicateRef{Adapter: config.ProviderAntigravityPrint, Mode: mode, Version: printcontract.Version, SHA256: printcontract.ContractDigest()}
}

func (v printInterpreter) Evaluate(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	if !input.Seal.Predicate.Equal(v.Reference()) {
		return taskinterpretation.Interpretation{}, fmt.Errorf("%w: antigravity predicate reference mismatch", taskfault.ErrIdentityMismatch)
	}
	if err := exitrecord.ValidateProviderExitRecord(&input.Seal); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if raw == nil {
		return taskinterpretation.Interpretation{}, errors.New("nil antigravity evidence")
	}
	if out == nil {
		return taskinterpretation.Interpretation{}, errors.New("nil antigravity answer sink")
	}

	var stdout printenv.Result
	stdoutReadErr := raw.Read(predicate.Stdout, func(reader io.Reader) error {
		stdout = printparser.Parse(reader, out)
		return stdout.Operation
	})
	var timeout bool
	stderrReadErr := raw.Read(predicate.Stderr, func(reader io.Reader) error {
		var err error
		timeout, err = printtimeout.Scan(reader)
		return err
	})
	if err := errors.Join(stdoutReadErr, stderrReadErr); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	return interpretEnvelopeWithOptions(input, stdout, timeout, v.classifyErrorBeforeIdentity, v.classifyAuthentication), nil
}

func interpretEnvelopeWithOptions(input predicate.Input, stdout printenv.Result, timeout, classifyErrorBeforeIdentity, classifyAuthentication bool) taskinterpretation.Interpretation {
	if input.Seal.InvocationState == exitrecord.InvocationStartFailed {
		return rejectedWithUsage(refusalProviderFailed+": start_failed", usageFromEnvelope(stdout.Envelope, taskusage.UsageReliabilityUnreliable))
	}
	if input.Seal.Error != "" {
		return rejectedWithUsage(refusalProviderFailed+": seal_error", unreliableUsage(stdout.Envelope))
	}
	if stdout.Semantic != nil {
		return rejectedWithUsage(refusalInvalidOutput, usageFromEnvelope(stdout.Envelope, taskusage.UsageReliabilityUnreliable))
	}
	if !printcontract.KnownStatus(stdout.Envelope.Status) {
		return rejectedWithUsage(refusalInvalidOutput, usageFromEnvelope(stdout.Envelope, taskusage.UsageReliabilityUnreliable))
	}
	if classifyErrorBeforeIdentity && stdout.Envelope.Status == printcontract.StatusError {
		if classifyAuthentication && isAuthenticationUnavailable(stdout.Envelope) {
			return rejectedWithUsage(refusalAuthenticationUnavailable, unreliableUsage(stdout.Envelope))
		}
		return rejectedWithUsage(providerFailureRefusal(stdout.Envelope), unreliableUsage(stdout.Envelope))
	}
	if err := validateConversation(stdout.Envelope.ConversationID, input.ExpectedSession, input.RecordedSession); err != nil {
		return rejectedWithUsage(refusalIdentityMismatch, usageFromEnvelope(stdout.Envelope, taskusage.UsageReliabilityUnreliable))
	}

	resultEnvelope := stdout.Envelope
	unreliable := unreliableUsage(resultEnvelope)

	if resultEnvelope.Status == printcontract.StatusError {
		return rejectedWithUsage(providerFailureRefusal(resultEnvelope), unreliable)
	}
	if resultEnvelope.ErrorSeen {
		return rejectedWithUsage(refusalInvalidOutput, unreliable)
	}
	if input.Seal.ExitCode != 0 {
		return rejectedWithUsage(fmt.Sprintf("%s: exit_code=%d", refusalProviderFailed, input.Seal.ExitCode), unreliable)
	}
	if timeout || !resultEnvelope.ResponseNonWS {
		return rejectedWithUsage(refusalIncompleteOutput, unreliable)
	}

	identity := &tasksession.SessionIdentity{Provider: config.ProviderAntigravityPrint, ConversationID: resultEnvelope.ConversationID}
	result := taskinterpretation.Interpretation{Verdict: task.VerdictCommitted, Session: identity, Usage: usageFromEnvelope(resultEnvelope, taskusage.UsageReliabilityReported)}
	return result
}

func rejected(reason string) taskinterpretation.Interpretation {
	return taskinterpretation.Interpretation{Verdict: task.VerdictRejected, Refusal: reason}
}

func rejectedWithUsage(reason string, usage []taskusage.UsageMetadata) taskinterpretation.Interpretation {
	result := rejected(reason)
	result.Usage = usage
	return result
}

func providerFailureRefusal(envelope printenv.Envelope) string {
	if !envelope.ErrorSeen || envelope.ErrorText == "" {
		return refusalProviderFailed + ": status=" + envelope.Status
	}
	return refusalProviderFailed + ": status=" + envelope.Status + ": " + envelope.ErrorText
}

func isAuthenticationUnavailable(envelope printenv.Envelope) bool {
	if envelope.Status != printcontract.StatusError || envelope.ConversationID != "" || !envelope.ResponseEmpty || !envelope.ErrorSeen {
		return false
	}
	if envelope.AuthenticationUnavailable {
		return true
	}
	return envelope.ErrorText == printcontract.AuthenticationErrorText
}

func validateConversation(id string, expected tasksession.SessionExpectation, recorded *tasksession.SessionIdentity) error {
	if !printidentity.ValidConversationID(id) {
		return errors.New("invalid antigravity conversation ID")
	}
	if expected.Required {
		if !printidentity.ValidConversationID(expected.ID) || expected.ID != id {
			return errors.New("expected antigravity conversation ID mismatch")
		}
	} else if expected.ID != "" {
		return errors.New("unexpected antigravity continuation ID")
	}
	if recorded != nil && (recorded.Provider != config.ProviderAntigravityPrint || recorded.ConversationID != id) {
		return errors.New("recorded antigravity conversation ID mismatch")
	}
	return nil
}

func unreliableUsage(envelope printenv.Envelope) []taskusage.UsageMetadata {
	return usageFromEnvelope(envelope, taskusage.UsageReliabilityUnreliable)
}

func usageFromEnvelope(envelope printenv.Envelope, reliability string) []taskusage.UsageMetadata {
	if envelope.Usage == nil && envelope.DurationSeconds == nil && envelope.NumTurns == nil {
		return nil
	}
	result := taskusage.UsageMetadata{
		Scope:           taskusage.UsageScopeConversationCumulative,
		Source:          taskusage.UsageSourceProviderEnvelope,
		Reliability:     reliability,
		DurationSeconds: envelope.DurationSeconds,
		NumTurns:        envelope.NumTurns,
	}
	if envelope.Usage != nil {
		result.InputTokens = envelope.Usage.InputTokens
		result.OutputTokens = envelope.Usage.OutputTokens
		result.ThinkingTokens = envelope.Usage.ThinkingTokens
		result.TotalTokens = envelope.Usage.TotalTokens
		result.CacheReadTokens = envelope.Usage.CacheReadTokens
	}
	return []taskusage.UsageMetadata{result}
}
