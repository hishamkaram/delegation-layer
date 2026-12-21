package runstream

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	opconfig "github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/outputcheck"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/runcontract"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/runusage"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

type interpreter struct {
	mode                string
	legacy              bool
	historicalCurrent   bool
	historicalCurrentV4 bool
	historicalCurrentV3 bool
}

// NewInterpreter returns the newest run-dialect JSONL interpreter.
func NewInterpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode}
}

func NewLegacyInterpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, legacy: true}
}

func NewHistoricalCurrentInterpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, historicalCurrent: true}
}

func NewHistoricalCurrentV3Interpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, historicalCurrentV3: true}
}

func NewHistoricalCurrentV4Interpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, historicalCurrentV4: true}
}

func (v interpreter) Reference() predicateref.PredicateRef {
	if v.legacy {
		return runcontract.LegacyReferenceForMode(v.mode)
	}
	if v.historicalCurrentV3 {
		return runcontract.HistoricalCurrentReferenceForMode(v.mode)
	}
	if v.historicalCurrentV4 {
		return runcontract.HistoricalCurrentV4ReferenceForMode(v.mode)
	}
	if v.historicalCurrent {
		return runcontract.HistoricalReferenceForMode(v.mode)
	}
	return runcontract.ReferenceForMode(v.mode)
}

func (v interpreter) Evaluate(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	return v.evaluateAgainst(input, raw, out, v.Reference())
}

func (v interpreter) evaluateAgainst(input predicate.Input, raw predicate.Evidence, out io.Writer, reference predicateref.PredicateRef) (taskinterpretation.Interpretation, error) {
	if v.Reference() == (predicateref.PredicateRef{}) {
		return taskinterpretation.Interpretation{}, fmt.Errorf("%w: unsupported OpenCode mode", taskfault.ErrIdentityMismatch)
	}
	if err := outputcheck.ValidateInput(input, raw, out, reference); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	state, err := readEvidence(raw, v.legacy || v.historicalCurrent, v.historicalCurrentV3, v.historicalCurrentV4)
	if err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if refusal := refusalFor(input, state); refusal != "" {
		result := outputcheck.RejectedWithUsage(refusal, currentUsageFromTotals(state, taskusage.UsageReliabilityUnreliable))
		if state.current {
			result.Diagnostics = append(result.Diagnostics, outputcheck.Diagnostic(refusal))
			result.Diagnostics = append(result.Diagnostics, openCodeCurrentUsageWarning(state)...)
		}
		return result, nil
	}
	if state.current {
		if err = raw.Read(predicate.Stdout, func(reader io.Reader) error {
			return copyOpenCodeCurrentAnswer(reader, state.currentTerminalStart, state.currentTerminalEnd, out)
		}); err != nil {
			return taskinterpretation.Interpretation{}, err
		}
	} else if err = writeAnswer(out, state.answer); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	session := tasksession.SessionIdentity{Provider: opconfig.ProviderOpenCodeRun, ConversationID: state.sessionID}
	result := taskinterpretation.Interpretation{
		Verdict: task.VerdictCommitted,
		Session: &session,
		Usage:   currentUsageFromTotals(state, taskusage.UsageReliabilityReported),
	}
	if state.current {
		result.Diagnostics = openCodeCurrentUsageWarning(state)
	}
	return result, nil
}

// Target is the explicit current predicate selected by recovery. Historical
// interpreter values expose it too so the registry can inspect one catalog.
func (v interpreter) Target() predicateref.PredicateRef { return v.Reference() }

// CanRecover permits only the same OpenCode wire and permission-mode
// revisions that preceded the current multi-step parser.
func (v interpreter) CanRecover(source predicateref.PredicateRef) bool {
	if v.legacy || v.historicalCurrent || v.historicalCurrentV3 || v.historicalCurrentV4 {
		return false
	}
	return source.Equal(runcontract.HistoricalReferenceForMode(v.mode)) || source.Equal(runcontract.HistoricalCurrentReferenceForMode(v.mode)) || source.Equal(runcontract.HistoricalCurrentV4ReferenceForMode(v.mode))
}

func (v interpreter) Recover(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	if !v.CanRecover(input.Seal.Predicate) {
		return taskinterpretation.Interpretation{}, task.ErrIncompatiblePredicate
	}
	return v.evaluateAgainst(input, raw, out, input.Seal.Predicate)
}

func readEvidence(raw predicate.Evidence, historical, strictCurrent, historicalCurrentV4 bool) (eventState, error) {
	var stdout eventState
	stdoutErr := raw.Read(predicate.Stdout, func(reader io.Reader) error {
		var err error
		if historical {
			stdout, err = parseHistoricalStdout(reader)
		} else if historicalCurrentV4 {
			stdout, err = parseHistoricalCurrentV4Stdout(reader)
		} else if strictCurrent {
			stdout, err = parseStrictCurrentStdout(reader)
		} else {
			stdout, err = parseStdout(reader)
		}
		return err
	})
	stderrErr := raw.Read(predicate.Stderr, providerjson.DrainReader)
	return stdout, errors.Join(stdoutErr, stderrErr)
}

func refusalFor(input predicate.Input, state eventState) string {
	if refusal := outputcheck.SealRefusal(input.Seal); refusal != "" {
		return refusal
	}
	if state.semanticFault() {
		return outputcheck.Malformed
	}
	if state.providerFail {
		return outputcheck.ProviderFailed
	}
	if !state.sessionSeen || !state.stepStarted {
		return outputcheck.Malformed
	}
	if !outputcheck.IdentityMatches(input, state.sessionID) {
		return outputcheck.Identity
	}
	if !state.terminal {
		return outputcheck.Incomplete
	}
	if state.current {
		if !state.currentTerminalText.seen || !state.currentTerminalText.nonblank {
			return outputcheck.Empty
		}
		return ""
	}
	if !state.terminalAnswerSeen || len(bytes.TrimSpace(state.terminalAnswer)) == 0 {
		return outputcheck.Empty
	}
	return ""
}

func currentUsageFromTotals(state eventState, reliability string) []taskusage.UsageMetadata {
	if !state.current {
		return runusage.Records(state.usage, reliability)
	}
	if !state.currentUsageReliable {
		reliability = taskusage.UsageReliabilityUnreliable
	}
	return runusage.Records(state.usage, reliability)
}

func openCodeCurrentUsageWarning(state eventState) []outputdiagnostic.OutputDiagnostic {
	if !state.current || !state.currentUsagePresent || state.currentUsageReliable {
		return nil
	}
	return []outputdiagnostic.OutputDiagnostic{{
		Code:    "optional_usage_unavailable",
		Message: "Optional OpenCode usage could not be interpreted; the answer was assessed independently.",
		Field:   "usage",
	}}
}

func writeAnswer(out io.Writer, answer []byte) error {
	if out == nil {
		return errors.New("nil OpenCode answer sink")
	}
	for len(answer) > 0 {
		chunk := answer
		if len(chunk) > answerChunkBytes {
			chunk = chunk[:answerChunkBytes]
		}
		written, err := out.Write(chunk)
		if err != nil {
			return err
		}
		if written != len(chunk) {
			return io.ErrShortWrite
		}
		answer = answer[len(chunk):]
	}
	return nil
}
