package stream

import (
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	answertext "github.com/hishamkaram/delegation-layer/internal/provider/codex/answer"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxoutcome "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/outcome"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex/signin"
	"github.com/hishamkaram/delegation-layer/internal/task"
	authdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/authentication"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

func evaluateCurrentInterpreter(v interpreter, input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	return evaluateCurrentInterpreterAgainst(v, input, raw, out, v.Reference())
}

func evaluateCurrentInterpreterAgainst(v interpreter, input predicate.Input, raw predicate.Evidence, out io.Writer, reference predicateref.PredicateRef) (taskinterpretation.Interpretation, error) {
	if err := validateCurrentEvaluationInput(input, raw, out, reference); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	state, missingLogin, err := readCurrentEvidence(raw, v.historicalCurrent)
	if err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	usage := state.usage.Records(taskusage.UsageReliabilityUnreliable)
	if refusal := currentRefusalFor(input, state, v.provider()); refusal != "" {
		result := cxoutcome.RejectedWithUsage(refusal, usage)
		result.Diagnostics = append(result.Diagnostics, v.rejectionDiagnostic(input, state.semantic, refusal, missingLogin))
		result.Diagnostics = append(result.Diagnostics, state.usage.Warning()...)
		return result, nil
	}
	var artifact answertext.Digest
	var present bool
	if v.provider() == cxcontract.Provider {
		artifact, present, err = answertext.ReadArtifact(raw, cxcontract.OutputName)
		if err != nil {
			return taskinterpretation.Interpretation{}, err
		}
	}
	finalDigest, err := answertext.CopyExec(raw, state.final.start, state.final.end, io.Discard)
	if err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if present && !artifact.Matches(finalDigest) {
		result := cxoutcome.RejectedWithUsage(cxoutcome.OutputConflict, usage)
		result.Diagnostics = append(result.Diagnostics, cxoutcome.Diagnostic(nil, cxoutcome.OutputConflict))
		result.Diagnostics = append(result.Diagnostics, state.usage.Warning()...)
		return result, nil
	}
	if _, err = answertext.CopyExec(raw, state.final.start, state.final.end, out); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	session := tasksession.SessionIdentity{Provider: v.provider(), ConversationID: state.threadID}
	result := taskinterpretation.Interpretation{
		Verdict: task.VerdictCommitted,
		Session: &session,
		Usage:   state.usage.Records(taskusage.UsageReliabilityReported),
	}
	result.Diagnostics = state.usage.Warning()
	return result, nil
}

func (v interpreter) rejectionDiagnostic(input predicate.Input, parseErr error, refusal string, missingLogin bool) outputdiagnostic.OutputDiagnostic {
	current := v.Reference().Equal(cxcontract.ReferenceForMode(v.mode))
	if !current && !v.historicalV4 || !exitedBeforeEvents(input.Seal) {
		return cxoutcome.Diagnostic(parseErr, refusal)
	}
	if current && missingLogin {
		return authdiagnostic.ProviderSignInFailureDiagnostic()
	}
	return outputdiagnostic.OutputDiagnostic{
		Code:    "provider_startup_failed",
		Message: "Codex exited before emitting structured task events; no structured cause is available.",
	}
}

func exitedBeforeEvents(seal exitrecord.ProviderExitRecord) bool {
	if seal.InvocationState != exitrecord.InvocationStarted || seal.Error != "" || seal.ExitCode <= 0 {
		return false
	}
	return slices.ContainsFunc(seal.RawManifest, func(entry rawmanifest.RawManifestEntry) bool {
		return entry.Path == "raw/stdout" && entry.Size == 0
	})
}

func validateCurrentEvaluationInput(input predicate.Input, raw predicate.Evidence, out io.Writer, reference predicateref.PredicateRef) error {
	if !input.Seal.Predicate.Equal(reference) {
		return fmt.Errorf("%w: current Codex predicate reference mismatch", taskfault.ErrIdentityMismatch)
	}
	if err := exitrecord.ValidateProviderExitRecord(&input.Seal); err != nil {
		return err
	}
	if raw == nil {
		return errors.New("nil current Codex evidence")
	}
	if out == nil {
		return errors.New("nil current Codex answer sink")
	}
	return nil
}

// CanRecover reports the same-wire revisions that the corrected current
// interpreter can re-evaluate without changing the original sealed input.
func (v interpreter) CanRecover(source predicateref.PredicateRef) bool {
	if v.provider() != cxcontract.Provider || !v.historicalV3 || v.mode != cxcontract.Mode && v.mode != cxcontract.WorkspaceWriteMode {
		return false
	}
	if source.Equal(cxcontract.HistoricalCurrentRuntimeReferenceForMode(v.mode)) {
		return true
	}
	if source.Equal(cxcontract.HistoricalRuntimeReferenceForMode(v.mode)) {
		return true
	}
	return v.mode == cxcontract.Mode && source.Equal(cxcontract.LegacyReference())
}

// Target is the explicit predicate selected by recovery. Historical and
// legacy interpreter values also expose the method so the registry can inspect
// one uniform catalog; CanRecover keeps them ineligible as recovery targets.
func (v interpreter) Target() predicateref.PredicateRef { return v.Reference() }

// Recover re-evaluates the original sealed evidence with the corrected
// selected-field parser. The source predicate in input.Seal is intentionally
// left untouched; the recovery coordinator owns the derived target record.
func (v interpreter) Recover(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	if !v.CanRecover(input.Seal.Predicate) {
		return taskinterpretation.Interpretation{}, task.ErrIncompatiblePredicate
	}
	return evaluateCurrentInterpreterAgainst(v, input, raw, out, input.Seal.Predicate)
}

func readCurrentEvidence(raw predicate.Evidence, requireItemStart bool) (currentEventState, bool, error) {
	var state currentEventState
	var missingLogin bool
	stdoutErr := raw.Read(predicate.Stdout, func(reader io.Reader) error {
		var err error
		state, err = parseCurrentStdout(reader, requireItemStart)
		return err
	})
	stderrErr := raw.Read(predicate.Stderr, func(reader io.Reader) error {
		var err error
		missingLogin, err = signin.Missing(reader)
		return err
	})
	return state, missingLogin, errors.Join(stdoutErr, stderrErr)
}

var _ predicate.RecoveryInterpreter = interpreter{}
