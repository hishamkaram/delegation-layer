package stream

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	answertext "github.com/hishamkaram/delegation-layer/internal/provider/claude/answer"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clidentity "github.com/hishamkaram/delegation-layer/internal/provider/claude/identity"
	clresult "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/internal/result"
	clpolicyversion "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/policy"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

const (
	refusalMalformed      = "invalid-output"
	refusalIdentity       = "identity-mismatch"
	refusalIncomplete     = "incomplete-output"
	refusalEmpty          = "empty-output"
	refusalRefused        = "refusal"
	refusalProviderFailed = "provider-failed"
	// refusalUnsupportedCompletion is the fixed advisory-policy refusal for an
	// undocumented completion reason; it never carries the provider value.
	refusalUnsupportedCompletion = "unsupported-completion"
)

type interpreter struct {
	streamReference         *predicateref.PredicateRef
	recoverySources         []predicateref.PredicateRef
	mode                    string
	legacy                  bool
	legacyPortable          bool
	nativeHistorical        bool
	historicalNativeCurrent bool
	// preAttribution identifies the claude:print current-wire revision sealed
	// before completion attribution; it replays only the single-result policy.
	preAttribution bool
	// unscoped identifies the retained claude:print revision of mode sealed
	// under the unscoped attribution policy; it is replay-only.
	unscoped bool
	// advisory retains the principal-only advisory revision for replay.
	advisory bool
	// projection retains the follow-up revision sealed before failed-request
	// classification for replay.
	projection bool
	// scoped identifies the retained claude:print revision of mode sealed
	// under the scoped policy and strict wire; it is replay-only and a
	// recovery source of the current revision.
	scoped bool
	// completion is selected by the caller only for caller-owned stream
	// references; claude:print revisions derive it from their identity.
	completion clpolicyversion.Completion
}

// NewInterpreter returns the immutable Claude print stream-json interpreter.
// An omitted mode preserves the historical read-only constructor behavior.
func NewInterpreter(modes ...string) predicate.Interpreter {
	mode := clcontract.Mode
	if len(modes) > 0 {
		mode = modes[0]
	}
	return interpreter{mode: mode}
}

func newPreAttributionInterpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, preAttribution: true}
}

func newUnscopedInterpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, unscoped: true}
}

func newAdvisoryInterpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, advisory: true}
}

func newProjectionInterpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, projection: true}
}

func newScopedInterpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, scoped: true}
}

func newLegacyInterpreter() predicate.Interpreter {
	return interpreter{mode: clcontract.Mode, legacy: true}
}

func newLegacyNativeInterpreter() predicate.Interpreter {
	return interpreter{mode: clcontract.Mode, nativeHistorical: true}
}

func newLegacyNativeWorkspaceWriteInterpreter() predicate.Interpreter {
	return interpreter{mode: clcontract.WorkspaceWriteMode, nativeHistorical: true}
}

func newHistoricalNativeInterpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, historicalNativeCurrent: true}
}

func newPreviousNativeProbeInterpreter(mode string) predicate.Interpreter {
	reference := clcontract.PreviousNativeProbeReferenceForMode(mode)
	return interpreter{mode: mode, streamReference: &reference}
}

func newLegacyPortableInterpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, legacyPortable: true}
}

// NewWorkspaceWriteInterpreter returns the Claude interpreter bound to the
// native bypassPermissions profile.
func NewWorkspaceWriteInterpreter() predicate.Interpreter {
	return NewInterpreter(clcontract.WorkspaceWriteMode)
}

func (v interpreter) Reference() predicateref.PredicateRef {
	if v.streamReference != nil {
		return *v.streamReference
	}
	if v.nativeHistorical {
		return clcontract.LegacyNativeReferenceForMode(v.mode)
	}
	if v.historicalNativeCurrent {
		return clcontract.HistoricalNativeReferenceForMode(v.mode)
	}
	if v.preAttribution {
		return clcontract.PreAttributionReferenceForMode(v.mode)
	}
	if v.unscoped {
		return clcontract.UnscopedReference(v.mode)
	}
	if v.scoped {
		return clcontract.ScopedReference(v.mode)
	}
	if v.advisory {
		return clcontract.AdvisoryReference(v.mode)
	}
	if v.projection {
		return clcontract.ProjectionReference(v.mode)
	}
	if v.legacy {
		return clcontract.LegacyReference()
	}
	if v.legacyPortable {
		return clcontract.LegacyPortableReferenceForMode(v.mode)
	}
	if v.mode == clcontract.WorkspaceWriteMode {
		return clcontract.WorkspaceWriteReference()
	}
	return clcontract.Reference()
}

// Evaluate interprets sealed stdout/stderr only. It does not own capture,
// process lifetime, sealing, or publication, and it returns operational reader
// and answer-writer faults to the core instead of turning them into a refusal.
func (v interpreter) Evaluate(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	return v.evaluateAgainst(input, raw, out, v.Reference())
}

func (v interpreter) evaluateAgainst(input predicate.Input, raw predicate.Evidence, out io.Writer, reference predicateref.PredicateRef) (taskinterpretation.Interpretation, error) {
	if err := validateEvaluationInput(v, input, raw, out, reference); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	state, err := readEvidence(raw, v)
	if err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if refusal := refusalForProvider(input, state, v.Reference().Adapter); refusal != "" {
		result := rejectedWithUsage(refusal, state.usageRecords(taskusage.UsageReliabilityUnreliable))
		if state.current {
			result.Quota = claudeQuotaAdvice(input, state, refusal, v.Reference().Adapter)
			result.Diagnostics = append(result.Diagnostics, claudeRejectionDiagnostic(input, state, refusal, v.Reference().Adapter))
			result.Diagnostics = append(result.Diagnostics, state.result.Usage.Warning(state.current)...)
		}
		return result, nil
	}
	if state.current {
		if err := raw.Read(predicate.Stdout, func(reader io.Reader) error {
			return writeClaudeCurrentAnswer(reader, state, v.completionPolicy(), out)
		}); err != nil {
			return taskinterpretation.Interpretation{}, err
		}
	} else if err := answertext.Write(out, []byte(state.result.Answer)); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	session := tasksession.SessionIdentity{Provider: v.Reference().Adapter, ConversationID: state.result.SessionID}
	result := taskinterpretation.Interpretation{
		Verdict: task.VerdictCommitted,
		Session: &session,
		Usage:   state.usageRecords(taskusage.UsageReliabilityReported),
	}
	if state.current {
		result.Diagnostics = state.result.Usage.Warning(state.current)
	}
	return result, nil
}

func validateEvaluationInput(v interpreter, input predicate.Input, raw predicate.Evidence, out io.Writer, reference predicateref.PredicateRef) error {
	if !input.Seal.Predicate.Equal(reference) {
		return fmt.Errorf("%w: Claude predicate reference mismatch", taskfault.ErrIdentityMismatch)
	}
	if err := exitrecord.ValidateProviderExitRecord(&input.Seal); err != nil {
		return err
	}
	if raw == nil {
		return errors.New("nil Claude evidence")
	}
	if out == nil {
		return errors.New("nil Claude answer sink")
	}
	return nil
}

// Target is the explicit current predicate selected by recovery. Historical
// interpreter values expose it too so the registry can inspect one uniform
// catalog, while CanRecover keeps them ineligible as targets.
func (v interpreter) Target() predicateref.PredicateRef { return v.Reference() }

// CanRecover permits only same-wire native revisions for the same permission
// mode. Legacy permission and portable revisions have different policy
// contracts and must remain replay-only. The current claude:print interpreter
// is the single recovery target for every earlier same-wire native revision
// whose rejected evidence it can accept. The frozen principal-only advisory
// revision shares the current verdict rules, so it is never a source: a
// recheck could only reject again. The frozen projection revision is no
// source either: every stream it rejects the current revision also rejects.
func (v interpreter) CanRecover(source predicateref.PredicateRef) bool {
	if v.legacy || v.legacyPortable || v.nativeHistorical || v.historicalNativeCurrent || v.preAttribution || v.unscoped || v.scoped || v.advisory || v.projection {
		return false
	}
	if len(v.recoverySources) > 0 {
		return slices.ContainsFunc(v.recoverySources, source.Equal)
	}
	if v.streamReference != nil {
		return false
	}
	return source.Equal(clcontract.HistoricalNativeReferenceForMode(v.mode)) ||
		source.Equal(clcontract.PreviousNativeProbeReferenceForMode(v.mode)) ||
		source.Equal(clcontract.PreAttributionReferenceForMode(v.mode)) ||
		source.Equal(clcontract.ScopedReference(v.mode))
}

// Recover re-evaluates the original sealed evidence with the current
// selected-field parser. The source predicate in input.Seal is intentionally
// left untouched; the recovery coordinator owns the derived target record.
func (v interpreter) Recover(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	if !v.CanRecover(input.Seal.Predicate) {
		return taskinterpretation.Interpretation{}, task.ErrIncompatiblePredicate
	}
	return v.evaluateAgainst(input, raw, out, input.Seal.Predicate)
}

// completionPolicy returns the reducer bound to this predicate identity. The
// current claude:print revision is the only advisory non-stream revision; the
// retained scoped and unscoped revisions keep their attribution policies.
func (v interpreter) completionPolicy() clpolicyversion.Completion {
	if v.streamReference != nil {
		return v.completion
	}
	if v.legacy || v.legacyPortable || v.nativeHistorical || v.historicalNativeCurrent || v.preAttribution {
		return clpolicyversion.Single
	}
	if v.unscoped {
		return clpolicyversion.Unscoped
	}
	if v.scoped {
		return clpolicyversion.Scoped
	}
	if v.advisory {
		return clpolicyversion.Advisory
	}
	if v.projection {
		return clpolicyversion.Projection
	}
	return clpolicyversion.Authentication
}

func readEvidence(raw predicate.Evidence, v interpreter) (eventState, error) {
	var stdout eventState
	stdoutErr := raw.Read(predicate.Stdout, func(reader io.Reader) error {
		var err error
		if v.nativeHistorical {
			stdout, err = parseHistoricalNativeStdoutForMode(reader, v.mode)
		} else if v.historicalNativeCurrent {
			stdout, err = parseHistoricalCurrentStdoutForMode(reader, v.mode)
		} else if v.legacy || v.legacyPortable {
			stdout, err = parseLegacyStdoutForMode(reader, v.mode)
		} else {
			stdout, err = parseStdoutForMode(reader, v.mode, v.completionPolicy())
		}
		return err
	})
	stderrErr := raw.Read(predicate.Stderr, providerjson.DrainReader)
	return stdout, errors.Join(stdoutErr, stderrErr)
}

func refusalFor(input predicate.Input, state eventState) string {
	return refusalForProvider(input, state, clcontract.Provider)
}

func refusalForProvider(input predicate.Input, state eventState, providerID string) string {
	if refusal := sealRefusal(input.Seal); refusal != "" {
		return refusal
	}
	if state.semanticFault() {
		return refusalMalformed
	}
	if !state.initSeen {
		return refusalMalformed
	}
	if !identityMatchesProvider(input, state.init.sessionID, providerID) {
		return refusalIdentity
	}
	if !state.resultSeen {
		// A failed leading acknowledgement keeps its canonical class instead of
		// hiding behind the missing caller result.
		if refusal := state.attribution.completionRefusal(); refusal != "" {
			return refusal
		}
		return refusalIncomplete
	}
	if refusal := state.attribution.resultRefusal(state.result); refusal != "" {
		return refusal
	}
	return state.attribution.completionRefusal()
}

// unsupportedCompletionField names the logical field of an unsupported
// completion with the same precedence as refusalForProvider.
func unsupportedCompletionField(state eventState) string {
	if state.resultSeen {
		if fault := state.attribution.resultFault(state.result); fault.refusal != "" {
			return fault.field
		}
	}
	return state.attribution.completionFault().field
}

// resultRefusalFor classifies one result; unknownStop is the policy's class
// for a stop_reason string outside the documented set.
func resultRefusalFor(result clresult.Record, unknownStop string) string {
	if result.Subtype != clresult.Success || result.IsError {
		if result.Diagnostic == "" {
			return fmt.Sprintf("%s: %s", refusalProviderFailed, result.Subtype)
		}
		return fmt.Sprintf("%s: %s: %s", refusalProviderFailed, result.Subtype, result.Diagnostic)
	}
	if result.Diagnostic != "" {
		return fmt.Sprintf("%s: success result includes error diagnostics: %s", refusalProviderFailed, result.Diagnostic)
	}
	if result.ErrorsPresent {
		return refusalProviderFailed + ": success result includes error diagnostics"
	}
	if !result.StopReasonNull && result.StopReasonSeen {
		if refusal := stopReasonRefusal(result.StopReason, unknownStop); refusal != "" {
			return refusal
		}
	}
	if !result.AnswerSeen {
		return refusalEmpty
	}
	if result.CurrentAnswerSet {
		if result.CurrentAnswer.HasNUL() || !result.CurrentAnswer.Nonblank() {
			return refusalEmpty
		}
		return ""
	}
	return emptyAnswerRefusal(result.Answer)
}

func (state eventState) usageRecords(reliability string) []taskusage.UsageMetadata {
	if !state.resultSeen {
		return nil
	}
	return state.result.Usage.Records(state.init.model, state.current, reliability)
}

// claudeRefusalDiagnostic is the sanitized diagnostic of a rejected current
// stream; an unsupported completion names its logical field, never a value.
func claudeRefusalDiagnostic(refusal string, state eventState) outputdiagnostic.OutputDiagnostic {
	diagnostic := claudeCurrentDiagnostic(refusal)
	if refusal == refusalUnsupportedCompletion {
		diagnostic.Field = unsupportedCompletionField(state)
	}
	return diagnostic
}

func claudeCurrentDiagnostic(refusal string) outputdiagnostic.OutputDiagnostic {
	diagnostic := outputdiagnostic.OutputDiagnostic{
		Code:    "provider_output_rejected",
		Message: "Claude output did not satisfy the recorded completion contract.",
	}
	switch {
	case refusal == refusalMalformed:
		diagnostic.Code = "invalid_output"
		diagnostic.Message = "Claude output contained invalid completion metadata."
	case refusal == refusalIdentity:
		diagnostic.Code = "identity_mismatch"
		diagnostic.Message = "Claude conversation identity did not match the task."
	case refusal == refusalIncomplete:
		diagnostic.Code = "incomplete_output"
		diagnostic.Message = "Claude output did not contain a complete successful result."
	case refusal == refusalEmpty:
		diagnostic.Code = "empty_output"
		diagnostic.Message = "Claude output did not contain a nonblank final answer."
	case refusal == refusalRefused:
		diagnostic.Code = "provider_refused"
		diagnostic.Message = "Claude declined or interrupted the requested completion."
	case refusal == refusalUnsupportedCompletion:
		diagnostic.Code = "unsupported_completion"
		diagnostic.Message = "Claude reported a completion reason that the recorded contract does not support."
	case strings.HasPrefix(refusal, refusalProviderFailed):
		diagnostic.Code = "provider_failed"
		diagnostic.Message = "Claude reported a failed or interrupted completion."
	}
	return diagnostic
}

func stopReasonRefusal(stopReason, unknown string) string {
	switch strings.ToLower(stopReason) {
	case "end_turn", "stop_sequence":
		return ""
	case "max_tokens":
		return refusalIncomplete
	case "refusal":
		return refusalRefused
	case "interrupted", "cancel", "cancelled", "canceled", "abort", "aborted":
		return refusalProviderFailed
	default:
		return unknown
	}
}

func emptyAnswerRefusal(answer string) string {
	if strings.TrimSpace(answer) == "" {
		return refusalEmpty
	}
	return ""
}

func sealRefusal(seal exitrecord.ProviderExitRecord) string {
	if seal.InvocationState == exitrecord.InvocationStartFailed {
		return refusalProviderFailed + ": start_failed: " + seal.Error
	}
	if seal.Error != "" {
		return refusalProviderFailed + ": seal_error: " + seal.Error
	}
	if seal.ExitCode != 0 {
		return fmt.Sprintf("%s: exit_code=%d", refusalProviderFailed, seal.ExitCode)
	}
	return ""
}

func identityMatchesProvider(input predicate.Input, sessionID, providerID string) bool {
	if !clcontract.ValidSessionID(sessionID) {
		return false
	}
	if !clidentity.SessionMatchesExpectation(input.Seal.RootID, input.Seal.TaskID, input.ExpectedSession, sessionID) {
		return false
	}
	if input.RecordedSession != nil && (input.RecordedSession.Provider != providerID || input.RecordedSession.ConversationID != sessionID) {
		return false
	}
	return true
}

func rejectedWithUsage(reason string, usage []taskusage.UsageMetadata) taskinterpretation.Interpretation {
	return taskinterpretation.Interpretation{Verdict: task.VerdictRejected, Refusal: reason, Usage: usage}
}

var _ predicate.Interpreter = interpreter{}
