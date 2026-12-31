package stream

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	cxanswer "github.com/hishamkaram/delegation-layer/internal/provider/codex/answer"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxoutcome "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/outcome"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

type interpreter struct {
	mode              string
	adapter           string
	legacy            bool
	historicalV4      bool
	historicalV3      bool
	historicalCurrent bool
	historicalRuntime bool
}

// NewInterpreter returns the immutable Codex exec JSONL interpreter.
// An omitted mode preserves the historical read-only constructor behavior.
func NewInterpreter(modes ...string) predicate.Interpreter {
	mode := cxcontract.Mode
	if len(modes) > 0 {
		mode = modes[0]
	}
	return interpreter{mode: mode, adapter: cxcontract.Provider}
}

func NewReviewInterpreter() predicate.Interpreter {
	return interpreter{mode: cxcontract.Mode, adapter: cxcontract.ReviewProvider}
}

func NewHistoricalV4Interpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, adapter: cxcontract.Provider, historicalV4: true}
}

func NewHistoricalV3Interpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, adapter: cxcontract.Provider, historicalV3: true}
}

func NewLegacyInterpreter() predicate.Interpreter {
	return interpreter{mode: cxcontract.Mode, legacy: true}
}

func NewHistoricalRuntimeInterpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, adapter: cxcontract.Provider, historicalRuntime: true}
}

func NewHistoricalCurrentInterpreter(mode string) predicate.Interpreter {
	return interpreter{mode: mode, adapter: cxcontract.Provider, historicalCurrent: true}
}

// NewWorkspaceWriteInterpreter returns the Codex interpreter bound to the
// native workspace-write sandbox contract.
func NewWorkspaceWriteInterpreter() predicate.Interpreter {
	return NewInterpreter(cxcontract.WorkspaceWriteMode)
}

func (v interpreter) Reference() predicateref.PredicateRef {
	if v.adapter == cxcontract.ReviewProvider {
		return cxcontract.ReviewReference()
	}
	if v.legacy {
		return cxcontract.LegacyReference()
	}
	if v.historicalV4 {
		return cxcontract.HistoricalV4ReferenceForMode(v.mode)
	}
	if v.historicalV3 {
		return cxcontract.HistoricalV3ReferenceForMode(v.mode)
	}
	if v.historicalCurrent {
		return cxcontract.HistoricalCurrentRuntimeReferenceForMode(v.mode)
	}
	if v.historicalRuntime {
		return cxcontract.HistoricalRuntimeReferenceForMode(v.mode)
	}
	if v.mode == cxcontract.WorkspaceWriteMode {
		return cxcontract.WorkspaceWriteReference()
	}
	if v.mode == cxcontract.UnrestrictedMode {
		return cxcontract.ReferenceForMode(v.mode)
	}
	return cxcontract.Reference()
}

func (v interpreter) Evaluate(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	if !v.legacy && !v.historicalRuntime {
		return evaluateCurrentInterpreter(v, input, raw, out)
	}
	return v.evaluateHistorical(input, raw, out)
}

func (v interpreter) evaluateHistorical(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	if err := validateEvaluationInput(v, input, raw, out); err != nil {
		return taskinterpretation.Interpretation{}, err
	}

	stdout, err := readEvidence(raw)
	if err != nil {
		return taskinterpretation.Interpretation{}, err
	}

	usage := stdout.usage.Records(taskusage.UsageReliabilityUnreliable)
	if refusal := refusalFor(input, stdout); refusal != "" {
		return cxoutcome.RejectedWithUsage(refusal, usage), nil
	}

	artifact, present, oversized, err := readOptionalOutput(raw)
	if err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if outputConflicts(artifact, present, oversized, stdout.finalMessage) {
		return cxoutcome.RejectedWithUsage(cxoutcome.OutputConflict, usage), nil
	}
	if err = cxanswer.Write(out, stdout.finalMessage); err != nil {
		return taskinterpretation.Interpretation{}, err
	}

	session := tasksession.SessionIdentity{Provider: cxcontract.Provider, ConversationID: stdout.threadID}
	return taskinterpretation.Interpretation{
		Verdict: task.VerdictCommitted,
		Session: &session,
		Usage:   stdout.usage.Records(taskusage.UsageReliabilityReported),
	}, nil
}

func (v interpreter) provider() string {
	if v.adapter == "" {
		return cxcontract.Provider
	}
	return v.adapter
}

func readEvidence(raw predicate.Evidence) (eventState, error) {
	var stdout eventState
	stdoutReadErr := raw.Read(predicate.Stdout, func(reader io.Reader) error {
		var err error
		stdout, err = parseStdout(reader)
		return err
	})
	stderrReadErr := raw.Read(predicate.Stderr, providerjson.DrainReader)
	return stdout, errors.Join(stdoutReadErr, stderrReadErr)
}

func refusalFor(input predicate.Input, stdout eventState) string {
	if refusal := cxoutcome.SealRefusal(input.Seal); refusal != "" {
		return refusal
	}
	if stdout.semanticFault() {
		return cxoutcome.Malformed
	}
	if stdout.terminalFailed || stdout.interrupted {
		return cxoutcome.ProviderFailed
	}
	if !stdout.threadSeen || !stdout.turnStarted {
		return cxoutcome.Malformed
	}
	if !cxoutcome.IdentityMatches(input, stdout.threadID) {
		return cxoutcome.Identity
	}
	if !stdout.turnCompleted {
		return cxoutcome.Incomplete
	}
	if !stdout.finalSeen || len(bytes.TrimSpace(stdout.finalMessage)) == 0 {
		return cxoutcome.Empty
	}
	return ""
}

func outputConflicts(artifact []byte, present, oversized bool, finalMessage []byte) bool {
	return present && (oversized || len(artifact) == 0 || !bytes.Equal(artifact, finalMessage))
}

func validateEvaluationInput(v interpreter, input predicate.Input, raw predicate.Evidence, out io.Writer) error {
	if !input.Seal.Predicate.Equal(v.Reference()) {
		return fmt.Errorf("%w: codex predicate reference mismatch", taskfault.ErrIdentityMismatch)
	}
	if err := exitrecord.ValidateProviderExitRecord(&input.Seal); err != nil {
		return err
	}
	if raw == nil {
		return errors.New("nil codex evidence")
	}
	if out == nil {
		return errors.New("nil codex answer sink")
	}
	return nil
}

func readOptionalOutput(raw predicate.Evidence) ([]byte, bool, bool, error) {
	named, ok := raw.(predicate.NamedEvidence)
	if !ok {
		return nil, false, false, errors.New("codex predicate requires named evidence")
	}
	var artifact []byte
	var oversized bool
	err := named.ReadNamed(cxcontract.OutputName, func(reader io.Reader) error {
		var readErr error
		artifact, oversized, readErr = readBounded(reader, cxcontract.MaxEventLineBytes)
		return readErr
	})
	if errors.Is(err, predicate.ErrEvidenceAbsent) {
		return nil, false, false, nil
	}
	if err != nil {
		return nil, false, false, err
	}
	return artifact, true, oversized, nil
}

// readBounded retains one byte beyond the semantic bound while continuing to
// consume the supplied reader. Oversize is a predicate conflict; reader
// failures remain operational errors and are returned to the core.
func readBounded(reader io.Reader, maxBytes int) ([]byte, bool, error) {
	if reader == nil {
		return nil, false, errors.New("nil codex evidence reader")
	}
	data := make([]byte, 0, maxBytes+1)
	buffer := make([]byte, cxcontract.ReadBufferBytes)
	tooLarge := false
	noProgress := 0
	for {
		n, err := reader.Read(buffer)
		if n < 0 || n > len(buffer) {
			return nil, tooLarge, fmt.Errorf("reader returned invalid byte count %d", n)
		}
		if n > 0 {
			noProgress = 0
			data, tooLarge = retainBounded(data, buffer[:n], maxBytes, tooLarge)
		} else if err == nil {
			noProgress++
			if noProgress >= 100 {
				return nil, tooLarge, io.ErrNoProgress
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return data, tooLarge, nil
			}
			return nil, tooLarge, err
		}
	}
}

func retainBounded(data, chunk []byte, maxBytes int, tooLarge bool) ([]byte, bool) {
	if len(data) < maxBytes+1 {
		remaining := maxBytes + 1 - len(data)
		if len(chunk) > remaining {
			chunk = chunk[:remaining]
		}
		data = append(data, chunk...)
	}
	if len(data) > maxBytes {
		tooLarge = true
	}
	return data, tooLarge
}
