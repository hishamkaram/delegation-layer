package stream

import (
	"errors"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	answertext "github.com/hishamkaram/delegation-layer/internal/provider/claude/answer"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	cllegacy "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/legacywire"
	clpolicyversion "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/policy"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

type interactionInterpreter struct {
	mode       string
	historical bool
	reference  *predicateref.PredicateRef
	// recovers marks the revision that rechecks evidence of earlier ones.
	recovers bool
	// completion is the reducer bound to this revision's identity: the current
	// revision accepts guidance, interactive-v8 diagnoses authentication,
	// interactive-v7 keeps its follow-up policy, interactive-v6 its
	// principal-only advisory policy, interactive-v5 its scoped attribution,
	// interactive-v4 its unscoped attribution, and the zero value is the frozen
	// single-result policy.
	completion clpolicyversion.Completion
}

func newInteractionInterpreter(mode string) predicate.Interpreter {
	return interactionInterpreter{mode: mode, completion: clpolicyversion.Guidance}
}

func newAuthenticationInteractionInterpreter(mode string) predicate.Interpreter {
	reference := clcontract.AuthenticationInteractionReference(mode)
	return interactionInterpreter{mode: mode, reference: &reference, completion: clpolicyversion.Authentication, recovers: true}
}

func newAdvisoryInteractionInterpreter(mode string) predicate.Interpreter {
	reference := clcontract.AdvisoryInteractionReference(mode)
	return interactionInterpreter{mode: mode, reference: &reference, completion: clpolicyversion.Advisory}
}

func newScopedInteractionInterpreter(mode string) predicate.Interpreter {
	reference := clcontract.ScopedInteractionReference(mode)
	return interactionInterpreter{mode: mode, reference: &reference, completion: clpolicyversion.Scoped}
}

func newUnscopedInteractionInterpreter(mode string) predicate.Interpreter {
	reference := clcontract.UnscopedInteractionReference(mode)
	return interactionInterpreter{mode: mode, reference: &reference, completion: clpolicyversion.Unscoped}
}

func newPreviousInteractionInterpreter(mode string) predicate.Interpreter {
	reference := clcontract.PreviousInteractionReference(mode)
	return interactionInterpreter{mode: mode, reference: &reference}
}

func newPreAttributionInteractionInterpreter(mode string) predicate.Interpreter {
	reference := clcontract.PreAttributionInteractionReference(mode)
	return interactionInterpreter{mode: mode, reference: &reference}
}

func (v interactionInterpreter) Reference() predicateref.PredicateRef {
	if v.reference != nil {
		return *v.reference
	}
	if v.historical {
		return clcontract.HistoricalInteractionReference(v.mode)
	}
	return clcontract.InteractionReference(v.mode)
}

func (v interactionInterpreter) Evaluate(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	return v.evaluateAgainst(input, raw, out, v.Reference())
}

func (v interactionInterpreter) evaluateAgainst(input predicate.Input, raw predicate.Evidence, out io.Writer, reference predicateref.PredicateRef) (taskinterpretation.Interpretation, error) {
	ref := v.Reference()
	if err := validateEvaluationInput(interpreter{mode: v.mode, streamReference: &ref}, input, raw, out, reference); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	p := newSealedClaudeInteraction(v, input)
	semantic, readErr := v.readInteractionStdout(raw, p)
	if err := errors.Join(readErr, raw.Read(predicate.Stderr, providerjson.DrainReader)); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if p.state.attribution == nil {
		// Frozen revisions publish the latest root result after settlement.
		p.state.resultSeen = p.resultSeen
	} else {
		p.state.attribution.finish(&p.state)
	}
	if !interactionStreamComplete(semantic, p.Complete()) {
		return v.incompleteInteractionResult(input, p), nil
	}
	if refusal := refusalForProvider(input, p.state, p.provider); refusal != "" {
		return v.refusedInteractionResult(input, refusal, p), nil
	}
	if err := v.writeInteractionAnswer(raw, p, out); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	return v.committedInteractionResult(p), nil
}

func newSealedClaudeInteraction(v interactionInterpreter, input predicate.Input) *claudeInteraction {
	p := &claudeInteraction{provider: v.Reference().Adapter, state: eventState{mode: v.mode, current: !v.historical, attribution: newCompletionAttribution(v.completion)}, turnID: "sealed", sealed: true, pending: map[string]claudePendingQuestion{}, agents: map[string]bool{}}
	if input.RecordedSession != nil {
		p.expected = input.RecordedSession.ConversationID
	} else if input.ExpectedSession.Required {
		p.expected = input.ExpectedSession.ID
	}
	return p
}

func (v interactionInterpreter) readInteractionStdout(raw predicate.Evidence, p *claudeInteraction) (error, error) {
	if v.historical {
		return v.readHistoricalInteractionStdout(raw, p)
	}
	return v.readCurrentInteractionStdout(raw, p)
}

func (v interactionInterpreter) readHistoricalInteractionStdout(raw predicate.Evidence, p *claudeInteraction) (error, error) {
	var semantic error
	readErr := raw.Read(predicate.Stdout, func(reader io.Reader) error {
		var parserErr error
		semantic, parserErr = providerjson.ReadJSONL(reader, clcontract.MaxEventLineBytes, func(line []byte) error {
			event, err := cllegacy.Decode(line)
			if err != nil {
				return err
			}
			if event.TypeName == "system" && p.expected == "" {
				p.expected, _, _ = cllegacy.ReadOptionalString(event.Fields, "session_id")
			}
			_, err = p.Receive(line)
			return err
		})
		return parserErr
	})
	return semantic, readErr
}

func (v interactionInterpreter) readCurrentInteractionStdout(raw predicate.Evidence, p *claudeInteraction) (error, error) {
	var semantic error
	readErr := raw.Read(predicate.Stdout, func(reader io.Reader) error {
		var parserErr error
		semantic, parserErr = providerjson.ReadRecords(reader, func(value providerjson.Value, _ uint64) error {
			if p.expected == "" {
				if event, err := p.state.attribution.decodeEvent(value); err == nil && event.TypeName == "system" {
					if session, sessionErr := streamfield.RequiredString(event.Fields, "session_id", 128); sessionErr == nil {
						p.expected = session
					}
				}
			}
			_, err := p.ReceiveRecord(value)
			return err
		})
		return parserErr
	})
	return semantic, readErr
}

func (v interactionInterpreter) writeInteractionAnswer(raw predicate.Evidence, p *claudeInteraction, out io.Writer) error {
	if !v.historical {
		return raw.Read(predicate.Stdout, func(reader io.Reader) error {
			return writeClaudeCurrentAnswer(reader, p.state, v.completion, out)
		})
	}
	return answertext.Write(out, []byte(p.state.result.Answer))
}

func (v interactionInterpreter) incompleteInteractionResult(input predicate.Input, p *claudeInteraction) taskinterpretation.Interpretation {
	// Without a caller result, only a failed leading acknowledgement of the
	// scoped policy can have recorded a refusal; keep its canonical class.
	if refusal := p.state.attribution.completionRefusal(); !p.state.resultSeen && refusal != "" {
		return v.refusedInteractionResult(input, refusal, p)
	}
	result := rejectedWithUsage(refusalIncomplete, nil)
	if !v.historical {
		result.Diagnostics = append(result.Diagnostics, claudeCurrentDiagnostic(refusalIncomplete))
		result.Diagnostics = append(result.Diagnostics, p.state.result.Usage.Warning(p.state.current)...)
	}
	return result
}

func (v interactionInterpreter) refusedInteractionResult(input predicate.Input, refusal string, p *claudeInteraction) taskinterpretation.Interpretation {
	result := rejectedWithUsage(refusal, p.state.usageRecords(taskusage.UsageReliabilityUnreliable))
	if p.state.attribution.acceptsGuidance() {
		result.Quota = claudeQuotaAdvice(input, p.state, refusal, p.provider)
	}
	if !v.historical {
		result.Diagnostics = append(result.Diagnostics, claudeRejectionDiagnostic(input, p.state, refusal, p.provider))
		result.Diagnostics = append(result.Diagnostics, p.state.result.Usage.Warning(p.state.current)...)
	}
	return result
}

func (v interactionInterpreter) committedInteractionResult(p *claudeInteraction) taskinterpretation.Interpretation {
	result := taskinterpretation.Interpretation{Verdict: task.VerdictCommitted, Session: &tasksession.SessionIdentity{Provider: p.provider, ConversationID: p.expected}, Usage: p.state.usageRecords(taskusage.UsageReliabilityReported)}
	if !v.historical {
		result.Diagnostics = p.state.result.Usage.Warning(p.state.current)
	}
	return result
}

func (v interactionInterpreter) Target() predicateref.PredicateRef { return v.Reference() }

// CanRecover keeps interactive-v8 the single recovery target for every earlier
// interactive revision of this mode whose rejected evidence it can accept. The
// frozen principal-only interactive-v6 shares its verdict rules, so it is never
// a source. The guidance revision needs evidence those tasks never recorded.
func (v interactionInterpreter) CanRecover(source predicateref.PredicateRef) bool {
	if !v.recovers {
		return false
	}
	return source.Equal(clcontract.HistoricalInteractionReference(v.mode)) || source.Equal(clcontract.PreviousInteractionReference(v.mode)) ||
		source.Equal(clcontract.PreAttributionInteractionReference(v.mode)) || source.Equal(clcontract.UnscopedInteractionReference(v.mode)) ||
		source.Equal(clcontract.ScopedInteractionReference(v.mode))
}

func (v interactionInterpreter) Recover(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	if !v.CanRecover(input.Seal.Predicate) {
		return taskinterpretation.Interpretation{}, task.ErrIncompatiblePredicate
	}
	return v.evaluateAgainst(input, raw, out, input.Seal.Predicate)
}

func interactionStreamComplete(semantic, completion error) bool {
	return semantic == nil && completion == nil
}
