package stream

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	answertext "github.com/hishamkaram/delegation-layer/internal/provider/pi/answer"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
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
	refusalProviderFailed = "provider-failed"
	sealErrorPrefix       = refusalProviderFailed + ": seal_error: "
)

type interpreter struct {
	mode    string
	version string
	legacy  bool
}

// NewInterpreter returns the immutable Pi JSON interpreter for mode. With no
// argument it returns the read-only interpreter for package compatibility.
func NewInterpreter(mode ...string) predicate.Interpreter {
	selected := picontract.ModeReadOnly
	if len(mode) > 0 && mode[0] != "" {
		selected = mode[0]
	}
	return interpreter{mode: selected, version: picontract.CurrentVersionForMode(selected)}
}

func NewLegacyInterpreter() predicate.Interpreter {
	return interpreter{mode: picontract.ModeReadOnly, version: picontract.LegacyPredicateVersion, legacy: true}
}

func NewReadOnlyV2Interpreter() predicate.Interpreter {
	return interpreter{mode: picontract.ModeReadOnly, version: picontract.HistoricalPredicateV2}
}

func NewHistoricalV3Interpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, version: picontract.HistoricalPredicateV3}
}

func NewHistoricalV4Interpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, version: picontract.PredicateVersion}
}

func NewHistoricalV5Interpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, version: picontract.CurrentPredicateVersion}
}

func NewHistoricalV7Interpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, version: "7"}
}

// NewPreOutcomeInterpreter replays the last fresh-default revision of mode
// before v9 (read-only v6, workspace-write v8) with its frozen evidence policy.
func NewPreOutcomeInterpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, version: picontract.PreOutcomeVersionForMode(mode)}
}

// NewHistoricalV9Interpreter replays v9 of mode with its frozen evidence policy.
func NewHistoricalV9Interpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, version: picontract.OutcomeEvidenceVersion}
}

func (i interpreter) Reference() predicateref.PredicateRef {
	return picontract.ReferenceForVersion(i.mode, i.version)
}

func (i interpreter) Evaluate(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	return i.evaluateAgainst(input, raw, out, i.Reference())
}

func (i interpreter) evaluateAgainst(input predicate.Input, raw predicate.Evidence, out io.Writer, reference predicateref.PredicateRef) (taskinterpretation.Interpretation, error) {
	if !picontract.ValidMode(i.mode) {
		return taskinterpretation.Interpretation{}, fmt.Errorf("%w: invalid Pi interpreter mode", taskfault.ErrIdentityMismatch)
	}
	if err := validateEvaluationInput(input, raw, out, reference); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	nativeRetryContract := i.version == picontract.PredicateVersion || i.version == picontract.HistoricalPredicateV3
	var stdout eventState
	var err error
	if options, current := currentEvidencePolicy(i.mode, i.version); current {
		stdout, err = readCurrentEvidence(raw, options)
	} else {
		stdout, err = readEvidenceWithOptions(raw, parserOptions{
			allowNativeRetry:          nativeRetryContract,
			settledTerminal:           nativeRetryContract,
			rejectTrailingRetryEnd:    i.version == picontract.PredicateVersion,
			requireAgentEndErrorMatch: i.version == picontract.PredicateVersion,
		})
	}
	if err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if refusal := refusalFor(input, stdout); refusal != "" {
		return rejected(stdout, refusal), nil
	}
	if stdout.current {
		if err = raw.Read(predicate.Stdout, func(reader io.Reader) error {
			return answertext.CopyMessage(reader, stdout.currentTurnMessageStart, stdout.currentTurnMessageEnd, out)
		}); err != nil {
			return taskinterpretation.Interpretation{}, err
		}
	} else if err = writeAnswer(out, stdout.turnText); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	return committed(stdout), nil
}

func rejected(state eventState, refusal string) taskinterpretation.Interpretation {
	result := taskinterpretation.Interpretation{Verdict: task.VerdictRejected, Refusal: refusal, Usage: state.usage.Records(taskusage.UsageReliabilityUnreliable)}
	if state.current {
		result.Diagnostics = append(result.Diagnostics, piCurrentDiagnostic(refusal))
		result.Diagnostics = append(result.Diagnostics, state.usage.Warning()...)
	}
	return result
}

func committed(state eventState) taskinterpretation.Interpretation {
	session := tasksession.SessionIdentity{Provider: picontract.Provider, ConversationID: state.sessionID}
	result := taskinterpretation.Interpretation{
		Verdict: task.VerdictCommitted,
		Session: &session,
		Usage:   state.usage.Records(taskusage.UsageReliabilityReported),
	}
	if state.current {
		result.Diagnostics = state.usage.Warning()
	}
	if state.extensionMessages && state.answerCut {
		result.Diagnostics = append(result.Diagnostics, outputdiagnostic.OutputDiagnostic{
			Code:    "earlier_text_cut_off",
			Message: "Pi reached its output limit earlier in this task and then went on. The text that was cut off is not part of the result; delegate attach shows it.",
		})
	}
	return result
}

func validateEvaluationInput(input predicate.Input, raw predicate.Evidence, out io.Writer, reference predicateref.PredicateRef) error {
	if !input.Seal.Predicate.Equal(reference) {
		return fmt.Errorf("%w: Pi predicate reference mismatch", taskfault.ErrIdentityMismatch)
	}
	if err := exitrecord.ValidateProviderExitRecord(&input.Seal); err != nil {
		return err
	}
	if raw == nil {
		return errors.New("nil Pi evidence")
	}
	if out == nil {
		return errors.New("nil Pi answer sink")
	}
	return nil
}

// Target is the explicit current predicate selected by recovery. Historical
// interpreter values expose it as well, but CanRecover keeps them replay-only.
func (i interpreter) Target() predicateref.PredicateRef { return i.Reference() }

// CanRecover permits the current parser to reassess the
// sealed evidence of every earlier current-wire revision for the same Pi
// permission mode. Those revisions share the wire, so the original seal and
// outcome stay untouched while the corrected policy is applied to the same
// bytes. Older policy revisions are deliberately not interchangeable evidence.
func (i interpreter) CanRecover(source predicateref.PredicateRef) bool {
	if i.legacy || i.version != picontract.CurrentVersionForMode(i.mode) {
		return false
	}
	for _, recoverable := range picontract.RecoverableReferencesForMode(i.mode) {
		if source.Equal(recoverable) {
			return true
		}
	}
	return false
}

// currentEvidencePolicy reports whether the predicate revision reads the
// record-aware current wire and the parser policy its contract binds. v9 opts
// into native outcome fields and v10 also accepts extension messages between
// turns; the earlier current-wire revisions (v5, read-only v6, workspace-write
// v7 and v8) keep the zero policy.
func currentEvidencePolicy(mode, version string) (parserOptions, bool) {
	switch {
	case version == picontract.ExtensionMessageVersion && picontract.ValidMode(mode):
		return parserOptions{nativeOutcome: true, extensionMessages: true}, true
	case version == picontract.OutcomeEvidenceVersion && picontract.ValidMode(mode):
		return parserOptions{nativeOutcome: true}, true
	case version == picontract.CurrentPredicateVersion:
		return parserOptions{}, true
	case mode == picontract.ModeReadOnly && version == picontract.PriorReadOnlyVersion:
		return parserOptions{}, true
	case mode == picontract.ModeWorkspaceWrite && (version == "7" || version == picontract.PriorWorkspaceVersion):
		return parserOptions{}, true
	default:
		return parserOptions{}, false
	}
}

func (i interpreter) Recover(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	if !i.CanRecover(input.Seal.Predicate) {
		return taskinterpretation.Interpretation{}, task.ErrIncompatiblePredicate
	}
	return i.evaluateAgainst(input, raw, out, input.Seal.Predicate)
}

func readEvidenceWithOptions(raw predicate.Evidence, options parserOptions) (eventState, error) {
	var stdout eventState
	stdoutErr := raw.Read(predicate.Stdout, func(reader io.Reader) error {
		var err error
		stdout, err = parseHistoricalStdout(reader, options)
		return err
	})
	stderrErr := raw.Read(predicate.Stderr, providerjson.DrainReader)
	return stdout, errors.Join(stdoutErr, stderrErr)
}

func readCurrentEvidence(raw predicate.Evidence, options parserOptions) (eventState, error) {
	var stdout eventState
	stdoutErr := raw.Read(predicate.Stdout, func(reader io.Reader) error {
		var err error
		stdout, err = parseStdout(reader, options)
		return err
	})
	stderrErr := raw.Read(predicate.Stderr, providerjson.DrainReader)
	return stdout, errors.Join(stdoutErr, stderrErr)
}

func refusalFor(input predicate.Input, state eventState) string {
	if refusal := sealRefusal(input.Seal); refusal != "" {
		return refusal
	}
	if state.semanticFault() || state.extensionMessageOpen {
		return refusalMalformed
	}
	if state.providerFail {
		return refusalProviderFailed
	}
	return refusalForCompletedCycle(input, state)
}

func refusalForCompletedCycle(input predicate.Input, state eventState) string {
	if !state.sessionSeen || !state.agentStarted || !state.turnStarted {
		return refusalMalformed
	}
	if !identityMatches(input, state.sessionID) {
		return refusalIdentity
	}
	if state.retryPending || !state.turnEnded || !state.agentEnded {
		return refusalIncomplete
	}
	if state.nativeOutcomeFailed {
		return refusalProviderFailed
	}
	if state.current {
		return currentCycleAnswerRefusal(state)
	}
	if historicalCycleAnswerEmpty(state) {
		return refusalEmpty
	}
	return ""
}

func currentCycleAnswerRefusal(state eventState) string {
	if !state.currentTurnText.Nonblank() || !state.currentAgentText.Nonblank() {
		return refusalEmpty
	}
	return ""
}

func historicalCycleAnswerEmpty(state eventState) bool {
	return len(bytes.TrimSpace(state.turnText)) == 0 || len(bytes.TrimSpace(state.agentText)) == 0
}

func piCurrentDiagnostic(refusal string) outputdiagnostic.OutputDiagnostic {
	if sealed, found := strings.CutPrefix(refusal, sealErrorPrefix); found {
		if diagnostic, ours := exectransport.RecordFaultDiagnostic(sealed); ours {
			return diagnostic
		}
	}
	diagnostic := outputdiagnostic.OutputDiagnostic{
		Code:    "provider_output_rejected",
		Message: "Pi output did not satisfy the recorded completion contract.",
	}
	switch {
	case refusal == refusalMalformed:
		diagnostic.Code = "invalid_output"
		diagnostic.Message = "Pi output contained invalid completion metadata."
	case refusal == refusalIdentity:
		diagnostic.Code = "identity_mismatch"
		diagnostic.Message = "Pi session identity did not match the task."
	case refusal == refusalIncomplete:
		diagnostic.Code = "incomplete_output"
		diagnostic.Message = "Pi output did not contain a complete successful cycle."
	case refusal == refusalEmpty:
		diagnostic.Code = "empty_output"
		diagnostic.Message = "Pi output did not contain a nonblank final answer."
	case strings.HasPrefix(refusal, refusalProviderFailed):
		diagnostic.Code = "provider_failed"
		diagnostic.Message = "Pi reported a failed or interrupted completion."
	}
	return diagnostic
}

func sealRefusal(seal exitrecord.ProviderExitRecord) string {
	if seal.InvocationState == exitrecord.InvocationStartFailed {
		return refusalProviderFailed + ": start_failed: " + seal.Error
	}
	if seal.Error != "" {
		return sealErrorPrefix + seal.Error
	}
	if seal.ExitCode != 0 {
		return fmt.Sprintf("%s: exit_code=%d", refusalProviderFailed, seal.ExitCode)
	}
	return ""
}

func identityMatches(input predicate.Input, sessionID string) bool {
	if !picontract.ValidSessionID(sessionID) {
		return false
	}
	if input.ExpectedSession.Required {
		if !picontract.ValidSessionID(input.ExpectedSession.ID) || input.ExpectedSession.ID != sessionID {
			return false
		}
	} else if input.ExpectedSession.ID != "" {
		return false
	}
	if input.RecordedSession != nil && (input.RecordedSession.Provider != picontract.Provider || input.RecordedSession.ConversationID != sessionID) {
		return false
	}
	return true
}

func writeAnswer(out io.Writer, data []byte) error {
	if out == nil {
		return errors.New("nil Pi answer sink")
	}
	for len(data) > 0 {
		chunk := data
		if len(chunk) > picontract.AnswerChunkBytes {
			chunk = chunk[:picontract.AnswerChunkBytes]
		}
		n, err := out.Write(chunk)
		if n < 0 || n > len(chunk) {
			return fmt.Errorf("answer writer returned invalid byte count %d", n)
		}
		if n > 0 {
			data = data[n:]
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

var _ predicate.Interpreter = interpreter{}
