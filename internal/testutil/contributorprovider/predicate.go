package contributorprovider

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider/answers"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

const (
	refusalMalformed       = "malformed-envelope"
	refusalIdentity        = "identity-mismatch"
	refusalEmptyOutput     = "empty-output"
	refusalOutputConflict  = "output-conflict"
	refusalProviderFailure = "provider-failed"
)

// interpreter serves one immutable revision. Only the current one accepts a
// turn with several answers.
type interpreter struct {
	reference predicateref.PredicateRef
	several   bool
}

// NewInterpreter returns the predicate of new tasks.
func NewInterpreter() predicate.Interpreter {
	return interpreter{reference: Reference(), several: true}
}

// NewFrozenInterpreter replays tasks recorded with version 1.
func NewFrozenInterpreter() predicate.Interpreter { return interpreter{reference: FrozenReference()} }

// Predicate is an alias convenient for deterministic fixture tests.
func Predicate() predicate.Interpreter { return NewInterpreter() }

func (i interpreter) Reference() predicateref.PredicateRef { return i.reference }

func (i interpreter) Evaluate(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	if err := i.validateEvaluationInput(input, raw, out); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	observed, malformed, evidenceErr := i.readTurn(raw)
	if evidenceErr != nil {
		return taskinterpretation.Interpretation{}, evidenceErr
	}
	if refusal := sealRefusal(input.Seal); refusal != "" {
		return rejected(refusal), nil
	}
	if malformed {
		return rejected(refusalMalformed), nil
	}
	return interpretTurn(input, observed, raw, out)
}

func (i interpreter) validateEvaluationInput(input predicate.Input, raw predicate.Evidence, out io.Writer) error {
	if !input.Seal.Predicate.Equal(i.reference) {
		return fmt.Errorf("%w: contributor-proof predicate reference mismatch", taskfault.ErrIdentityMismatch)
	}
	if err := exitrecord.ValidateProviderExitRecord(&input.Seal); err != nil {
		return err
	}
	if raw == nil {
		return errors.New("nil contributor-proof evidence")
	}
	if out == nil {
		return errors.New("nil contributor-proof answer sink")
	}
	return nil
}

func sealRefusal(seal exitrecord.ProviderExitRecord) string {
	if seal.InvocationState == exitrecord.InvocationStartFailed {
		return refusalProviderFailure + ": start_failed: " + seal.Error
	}
	if seal.Error != "" {
		return refusalProviderFailure + ": seal_error: " + seal.Error
	}
	if seal.ExitCode != 0 {
		return fmt.Sprintf("%s: exit_code=%d", refusalProviderFailure, seal.ExitCode)
	}
	return ""
}

func interpretTurn(input predicate.Input, observed turn, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	if !identityMatches(input, observed) {
		return rejected(refusalIdentity), nil
	}
	if !observed.several {
		if refusal := singleRefusal(observed); refusal != "" {
			return rejected(refusal), nil
		}
	}
	named, ok := raw.(predicate.NamedEvidence)
	if !ok {
		return taskinterpretation.Interpretation{}, errors.New("contributor-proof requires named evidence")
	}
	artifact, present, err := readOptionalArtifact(named)
	if err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if present {
		if refusal := artifactRefusal(observed, artifact); refusal != "" {
			return rejected(refusal), nil
		}
	}
	if err = answers.Write(out, observed.answers); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	session := tasksession.SessionIdentity{Provider: Provider, ConversationID: observed.sessionID}
	return taskinterpretation.Interpretation{Verdict: task.VerdictCommitted, Session: &session}, nil
}

func singleRefusal(observed turn) string {
	answer := observed.answers[0].Text
	blank := strings.TrimSpace(answer) == ""
	switch {
	case observed.status == "rejected" && blank:
		return refusalMalformed
	case observed.status == "rejected":
		return "provider-rejected: " + answer
	case blank:
		return "empty-answer"
	default:
		return ""
	}
}

func artifactRefusal(observed turn, artifact []byte) string {
	switch {
	case observed.several:
		return refusalOutputConflict
	case len(artifact) == 0:
		return refusalEmptyOutput
	case string(artifact) != observed.answers[0].Text:
		return refusalOutputConflict
	default:
		return ""
	}
}

func (i interpreter) readTurn(raw predicate.Evidence) (turn, bool, error) {
	var observed turn
	var malformed bool
	stdoutErr := raw.Read(predicate.Stdout, func(reader io.Reader) error {
		data, err := boundedio.ReadBounded(reader, MaxEnvelopeBytes)
		if errors.Is(err, controlrecord.ErrControlRecordTooBig) {
			malformed = true
			return nil
		}
		if err != nil {
			return err
		}
		if observed, err = decodeTurn(data, i.several); err != nil {
			malformed = true
		}
		return nil
	})
	stderrErr := raw.Read(predicate.Stderr, func(reader io.Reader) error {
		_, err := io.Copy(io.Discard, reader)
		return err
	})
	return observed, malformed, errors.Join(stdoutErr, stderrErr)
}

func identityMatches(input predicate.Input, observed turn) bool {
	if observed.taskID != input.Seal.TaskID {
		return false
	}
	expected := "session-" + input.Seal.TaskID
	if input.ExpectedSession.Required {
		expected = input.ExpectedSession.ID
	}
	if observed.sessionID != expected {
		return false
	}
	if input.RecordedSession != nil && (input.RecordedSession.Provider != Provider || input.RecordedSession.ConversationID != observed.sessionID) {
		return false
	}
	return true
}

func readOptionalArtifact(named predicate.NamedEvidence) ([]byte, bool, error) {
	var artifact []byte
	err := named.ReadNamed(OutputName, func(reader io.Reader) error {
		var err error
		// One byte beyond the envelope bound is enough to prove disagreement
		// with any admissible answer. Size overflow is semantic conflict, not
		// an evidence-reader failure; actual I/O errors still propagate.
		artifact, err = io.ReadAll(io.LimitReader(reader, MaxEnvelopeBytes+1))
		return err
	})
	if errors.Is(err, predicate.ErrEvidenceAbsent) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return artifact, true, nil
}

func rejected(reason string) taskinterpretation.Interpretation {
	return taskinterpretation.Interpretation{Verdict: task.VerdictRejected, Refusal: reason}
}

func validSessionID(id string) bool {
	const prefix = "session-"
	if !strings.HasPrefix(id, prefix) {
		return false
	}
	return recordid.ValidateTaskID(strings.TrimPrefix(id, prefix)) == nil
}
