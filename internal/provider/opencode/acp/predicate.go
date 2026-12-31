package acp

import (
	"errors"
	"fmt"
	"io"

	opconfig "github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/question"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/outputcheck"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

const (
	// PredicateVersion is the current ACP output contract: the answer is
	// the final root message run of the prompt.
	PredicateVersion = "acp-v2"
	// acpV1PredicateVersion is the original ACP output contract, whose answer
	// is every root text chunk of the prompt. It stays registered for
	// admitted records and their sealed evidence.
	acpV1PredicateVersion = "acp-v1"
	// acpInteractivePredicateVersion is the ACP output contract of a task whose
	// requester can answer questions and guide the turn.
	acpInteractivePredicateVersion = "acp-interactive-v1"
)

// acpSelection names how an ACP output contract selects the answer from the
// root agent_message_chunk updates of the prompt.
type acpSelection int

const (
	// acpSelectWholeTurn is acp-v1: every root text chunk is the answer.
	acpSelectWholeTurn acpSelection = iota + 1
	// acpSelectFinalRun is acp-v2: the final root message run is the answer.
	acpSelectFinalRun
	// acpSelectGuided is acp-interactive-v1: acp-v2, plus the messages that
	// guidance would otherwise cut from the answer.
	acpSelectGuided
)

// The contract templates are the immutable
// descriptions of the ACP result contracts. They describe adapter behavior,
// not an OpenCode release. The mode and its permission policy are
// substituted per mode.
const acpV1ContractTemplate = `{"adapter":"opencode:run","mode":"%s","version":"acp-v1","native":"OpenCode ACP JSON-RPC 2.0 stdio agent launched as opencode acp","permissions":"%s; OpenCode owns configuration, MCP servers, hooks, plugins, skills, authentication, and native policy; the client advertises no filesystem, terminal, elicitation, authentication, or child-session capability and answers every other native request with JSON-RPC -32601","requests":"one request at a time with integer IDs 1, 2, 3...: initialize with protocolVersion 1; session/new for a fresh task or session/resume of the exact recorded session for a continuation; session/set_config_option for mode, then an explicit model, then an explicit non-default effort, each acknowledged by currentValue for it and every earlier option; one session/prompt whose content is a fixed header text block followed by the unmodified brief","events":"every frame is a JSON-RPC 2.0 object; responses must answer the single outstanding request exactly once; every session/update and permission request names the task session; ordered root agent_message_chunk text during the prompt is the answer and updates tagged _meta opencode/child-session are excluded; other notifications and update kinds are advisory; records after the terminal response are validated, and a native request, response, or root answer text after it is a fault","success":"exit_code=0, sealed error empty, a session/prompt response with stopReason end_turn, one matching session identity, and non-whitespace root answer text","failure":"malformed JSON-RPC, a wrong or duplicate response, a session mismatch, a missing resume capability, a JSON-RPC error, an unacknowledged configuration, any other stopReason, missing terminal response, child-only or blank answer, nonzero exit, start failure, or seal error rejects","usage":"the terminal prompt response usage is exposed with unknown scope; absent counters stay null and malformed usage is ignored"}` + "\n"

const acpV2ContractTemplate = `{"adapter":"opencode:run","mode":"%s","version":"acp-v2","native":"OpenCode ACP JSON-RPC 2.0 stdio agent launched as opencode acp","permissions":"%s; OpenCode owns configuration, MCP servers, hooks, plugins, skills, authentication, and native policy; the client advertises no filesystem, terminal, elicitation, authentication, or child-session capability and answers every other native request with JSON-RPC -32601","requests":"one request at a time with integer IDs 1, 2, 3...: initialize with protocolVersion 1; session/new for a fresh task or session/resume of the exact recorded session for a continuation; session/set_config_option for mode, then an explicit model, then an explicit non-default effort, each acknowledged by currentValue for it and every earlier option; one session/prompt whose content is a fixed header text block followed by the unmodified brief","events":"every frame is a JSON-RPC 2.0 object; responses must answer the single outstanding request exactly once; every session/update and permission request names the task session; root agent_message_chunk updates during the prompt form message runs, each a maximal sequence of root chunks naming one messageId compared by its decoded string, and updates tagged _meta opencode/child-session are excluded; thoughts, tool calls, plans, usage, child updates, other update kinds, and other notifications are advisory and never end a run; the answer is the ordered root text of the final run, whose nontext chunks count toward the run; when a root chunk has no messageId or a null one, or the final messageId also names an earlier run, the answer is all ordered root text of the prompt and a diagnostic reports the unavailable or ambiguous boundary; records after the terminal response are validated, and a native request, response, or root answer text after it is a fault","success":"exit_code=0, sealed error empty, a session/prompt response with stopReason end_turn, one matching session identity, and non-whitespace selected answer text","failure":"malformed JSON-RPC, a duplicated root messageId or one that is neither a string nor null, a wrong or duplicate response, a session mismatch, a missing resume capability, a JSON-RPC error, an unacknowledged configuration, any other stopReason, missing terminal response, child-only or blank selected answer, nonzero exit, start failure, or seal error rejects","usage":"the terminal prompt response usage is exposed with unknown scope; absent counters stay null and malformed usage is ignored"}` + "\n"

const acpInteractiveContractTemplate = `{"adapter":"opencode:run","mode":"%s","version":"acp-interactive-v1","native":"OpenCode ACP JSON-RPC 2.0 stdio agent launched as opencode acp","permissions":"%s; OpenCode owns configuration, MCP servers, hooks, plugins, skills, authentication, and native policy; the client advertises form elicitation and no filesystem, terminal, authentication, or child-session capability, and answers every native request other than a permission request or question with JSON-RPC -32601; an answered question grants no permission","requests":"one request at a time with integer IDs 1, 2, 3...: initialize with protocolVersion 1; session/new for a fresh task or session/resume of the exact recorded session for a continuation; session/set_config_option for mode, then an explicit model, then an explicit non-default effort, each acknowledged by currentValue for it and every earlier option; one session/prompt whose content is a fixed header text block followed by the unmodified brief; when initialize offers _meta.steering.supported true, each guidance message is one _session/steering request with the string ID delegate-steer- followed by its message ID, whose prompt is a fixed header text block followed by the unmodified message","questions":"elicitation/create in form mode for the task session during the prompt is shown to the requester; text, single-choice, and multiple-choice fields are supported; a choice and the optional text field OpenCode adds to it for a typed answer are one question; a request in another mode gets JSON-RPC -32602 and any other request that cannot be shown is declined, each with a diagnostic; at most 64 questions wait at once, and one more, or one that no longer fits the saved interaction, is a fault; a question gets one response, which is the accepted, declined, or cancelled reply, or JSON-RPC -32800 when $/cancel_request withdraws it first","events":"every frame is a JSON-RPC 2.0 object; responses must answer the single outstanding request or one guidance message exactly once; a guidance response that is an error or has outcome promptRequired refuses the message, and any other accepts it; every session/update, permission request, and question that names a session names the task session; root agent_message_chunk updates during the prompt form message runs, each a maximal sequence of root chunks naming one messageId compared by its decoded string, and updates tagged _meta opencode/child-session are excluded; thoughts, tool calls, plans, usage, child updates, other update kinds, and other notifications are advisory and never end a run; the answer is the ordered root text of the final run, whose nontext chunks count toward the run; a root tool call runs until it is reported completed or failed or a new run begins; at most 1024 running root tool calls are followed at once, and one more counts as running until a new run begins; accepted guidance also keeps the run it interrupts, meaning the latest run when no root thought or tool call was seen after its last chunk, or when no root tool call is running and that run continues before one starts; accepted guidance that interrupts no run while no root tool call is running also keeps the next run if no root tool call starts before that run or between its first chunk and another run after it, and a diagnostic locates a next run that is left out because a root tool call started after its first chunk; when a root tool call starts after a run is kept and before the next run, a diagnostic reports the kept run unless it is blank or the final run; blank kept runs are dropped, one remaining run is byte-exact, and several use the delegate responses v1 format with origin caller for the first and guidance for each later one; when a root chunk has no messageId or a null one, or the messageId of the final or a kept run also names another run, the answer is all ordered root text of the prompt and a diagnostic reports the unavailable or ambiguous boundary; records after the terminal response are validated, and a native request, root answer text, or response after it is a fault, except the first response to a guidance message, which changes nothing","success":"exit_code=0, sealed error empty, a session/prompt response with stopReason end_turn, one matching session identity, and non-whitespace selected answer text","failure":"malformed JSON-RPC, a duplicated root messageId or one that is neither a string nor null, a wrong or duplicate response, a session mismatch, a missing resume capability, a JSON-RPC error, an unacknowledged configuration, any other stopReason, a guidance response that is repeated or names no guidance message, missing terminal response, child-only or blank selected answer, nonzero exit, start failure, or seal error rejects","usage":"the terminal prompt response usage is exposed with unknown scope; absent counters stay null and malformed usage is ignored"}` + "\n"

func ContractForMode(mode string) string { return acpContract(acpSelectFinalRun, mode) }

func acpContract(selection acpSelection, mode string) string {
	template := acpV2ContractTemplate
	switch selection {
	case acpSelectWholeTurn:
		template = acpV1ContractTemplate
	case acpSelectGuided:
		template = acpInteractiveContractTemplate
	case acpSelectFinalRun:
	}
	switch mode {
	case opconfig.ModeReadOnly:
		return fmt.Sprintf(template, mode, "read-only selects the native plan agent through session/set_config_option and answers native permission requests with the offered reject_once option, or cancelled when none is offered")
	case opconfig.ModeWorkspaceWrite:
		return fmt.Sprintf(template, mode, "workspace-write selects the native build agent through session/set_config_option and answers native permission requests with the offered allow_once option; the adapter does not impose an independent workspace boundary")
	default:
		return ""
	}
}

// ReferenceForMode returns the current (acp-v2) reference for mode.
func ReferenceForMode(mode string) predicateref.PredicateRef {
	return acpReference(acpSelectFinalRun, mode)
}

// V1ReferenceForMode returns the original acp-v1 reference for mode.
func V1ReferenceForMode(mode string) predicateref.PredicateRef {
	return acpReference(acpSelectWholeTurn, mode)
}

// CurrentReference returns the reference of a new task: the interactive
// contract when its requester can answer questions and guide it.
func CurrentReference(mode string, interactive bool) predicateref.PredicateRef {
	if interactive {
		return InteractiveReferenceForMode(mode)
	}
	return ReferenceForMode(mode)
}

// InteractiveReferenceForMode returns the reference of an interactive task.
func InteractiveReferenceForMode(mode string) predicateref.PredicateRef {
	return acpReference(acpSelectGuided, mode)
}

func acpReference(selection acpSelection, mode string) predicateref.PredicateRef {
	contract := acpContract(selection, mode)
	if contract == "" {
		return predicateref.PredicateRef{}
	}
	version := PredicateVersion
	switch selection {
	case acpSelectWholeTurn:
		version = acpV1PredicateVersion
	case acpSelectGuided:
		version = acpInteractivePredicateVersion
	case acpSelectFinalRun:
	}
	return predicateref.PredicateRef{Adapter: opconfig.ProviderOpenCodeRun, Mode: mode, Version: version, SHA256: taskdigest.ComputeSHA256([]byte(contract))}
}

// KnownReference reports whether reference is exactly one registered
// ACP output contract for mode.
func KnownReference(mode string, reference predicateref.PredicateRef) bool {
	if reference == (predicateref.PredicateRef{}) {
		return false
	}
	return reference.Equal(ReferenceForMode(mode)) || reference.Equal(V1ReferenceForMode(mode)) || reference.Equal(InteractiveReferenceForMode(mode))
}

// acpInterpreter replays the sealed ACP stdout through the same reducer the
// live protocol used. Collection and recheck are offline: it starts no
// protocol factory and no native process. Its selection is fixed by the
// recorded predicate version.
type acpInterpreter struct {
	mode      string
	selection acpSelection
}

// Contract returns the current default workspace-write predicate contract.
func Contract() string { return ContractForMode(opconfig.ModeWorkspaceWrite) }

// ContractDigest returns the digest of the default workspace-write contract.
func ContractDigest() string { return taskdigest.ComputeSHA256([]byte(Contract())) }

// Reference returns the current predicate reference for the default
// workspace-write profile.
func Reference() predicateref.PredicateRef { return ReferenceForMode(opconfig.ModeWorkspaceWrite) }

// NewInterpreter returns the current OpenCode ACP interpreter. With no
// argument it returns the default workspace-write profile for compatibility
// with other single-mode provider packages.
func NewInterpreter(modes ...string) predicate.Interpreter {
	mode := opconfig.ModeWorkspaceWrite
	if len(modes) > 0 {
		mode = modes[0]
	}
	return acpInterpreter{mode: mode, selection: acpSelectFinalRun}
}

func NewV1Interpreter(mode string) predicate.Interpreter {
	return acpInterpreter{mode: mode, selection: acpSelectWholeTurn}
}

// NewInteractiveInterpreter returns the interpreter of an interactive task.
func NewInteractiveInterpreter(mode string) predicate.Interpreter {
	return acpInterpreter{mode: mode, selection: acpSelectGuided}
}

func (v acpInterpreter) Reference() predicateref.PredicateRef {
	return acpReference(v.selection, v.mode)
}

func (v acpInterpreter) Evaluate(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	if err := outputcheck.ValidateInput(input, raw, out, v.Reference()); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if input.RequestedConfig.Permission != v.mode {
		return taskinterpretation.Interpretation{}, fmt.Errorf("%w: OpenCode ACP request context does not match the predicate mode", taskfault.ErrIdentityMismatch)
	}
	replay := acpReplay{input: input, raw: raw, interactive: v.selection == acpSelectGuided}
	switch v.selection {
	case acpSelectWholeTurn:
		return evaluateWholeTurn(replay, out)
	case acpSelectGuided:
		return evaluateGuided(replay, out)
	case acpSelectFinalRun:
	}
	return evaluateFinalRun(replay, out)
}

// evaluateWholeTurn is the acp-v1 interpretation: every root text chunk of
// the prompt is the answer.
func evaluateWholeTurn(replay acpReplay, out io.Writer) (taskinterpretation.Interpretation, error) {
	session, err := replay.run(nil, nil, nil)
	if err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if refusal := acpRefusal(replay.input, session); refusal != "" {
		return acpRejection(refusal, session, acpDiagnostic(refusal)), nil
	}
	streamed, err := replay.run(out, nil, nil)
	if err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if streamed.completion() != nil || streamed.session != session.session {
		return taskinterpretation.Interpretation{}, unstableReplay()
	}
	return acpCommitted(session), nil
}

// acpRejection rejects with the diagnostic that explains the refusal, then any
// answer selection diagnostics, the optional usage warning, and any unshown
// question. The explanation stays first: callers show it as the error.
func acpRejection(refusal string, session *acpSession, explanation outputdiagnostic.OutputDiagnostic, selection ...outputdiagnostic.OutputDiagnostic) taskinterpretation.Interpretation {
	result := outputcheck.RejectedWithUsage(refusal, session.usage.Records(taskusage.UsageReliabilityUnreliable))
	diagnostics := append([]outputdiagnostic.OutputDiagnostic{explanation}, selection...)
	diagnostics = append(append(diagnostics, session.usage.Warning("OpenCode")...), session.questions.Diagnostics()...)
	for _, diagnostic := range session.declinedQuestions() {
		if diagnostic.Code != explanation.Code {
			diagnostics = append(diagnostics, diagnostic)
		}
	}
	result.Diagnostics = diagnostics
	return result
}

// acpCommitted commits the replayed session with any answer selection
// diagnostics, the optional usage warning, then any unshown question.
func acpCommitted(session *acpSession, selection ...outputdiagnostic.OutputDiagnostic) taskinterpretation.Interpretation {
	diagnostics := append(append([]outputdiagnostic.OutputDiagnostic(nil), selection...), session.usage.Warning("OpenCode")...)
	diagnostics = append(append(diagnostics, session.questions.Diagnostics()...), session.declinedQuestions()...)
	return taskinterpretation.Interpretation{
		Verdict:     task.VerdictCommitted,
		Session:     &tasksession.SessionIdentity{Provider: opconfig.ProviderOpenCodeRun, ConversationID: session.session},
		Usage:       session.usage.Records(taskusage.UsageReliabilityReported),
		Diagnostics: diagnostics,
	}
}

// declinedQuestions reports the questions of an interactive task that Delegate
// could not show.
func (s *acpSession) declinedQuestions() []outputdiagnostic.OutputDiagnostic {
	if s.user == nil {
		return nil
	}
	return s.user.asked.Diagnostics()
}

// acpReplay is the sealed evidence of one task and the kind of reducer that
// reads it.
type acpReplay struct {
	input       predicate.Input
	raw         predicate.Evidence
	interactive bool
}

// run feeds every sealed stdout record to a fresh reducer. Semantic
// faults stay in the reducer; only evidence read faults, answer sink
// failures, and read failures of an optional observer are returned as errors.
// runs, when present, observes root message runs and selects the streamed
// text; questions, when present, observes unshown questions.
func (r acpReplay) run(sink io.Writer, runs *acpMessageRuns, questions *question.Observer) (*acpSession, error) {
	input, raw := r.input, r.raw
	session, err := newACPSession(input.RequestedConfig.Permission, input.RequestedConfig, input.ExpectedSession, nil)
	if err != nil {
		return nil, err
	}
	if r.interactive {
		session.user = &acpUserChannel{}
	}
	if _, err = session.begin(); err != nil {
		return nil, err
	}
	session.answer.sink = sink
	session.answer.runs = runs
	session.questions = questions
	stdoutErr := raw.Read(predicate.Stdout, func(reader io.Reader) error {
		semanticErr, readErr := providerjson.ReadRecords(reader, func(value providerjson.Value, _ uint64) error {
			_, receiveErr := session.receive(value)
			return receiveErr
		})
		// A semantic fault is evidence, kept by the reducer for the verdict.
		if semanticErr != nil && session.fault == nil {
			session.fault = semanticErr
		}
		return readErr
	})
	stderrErr := raw.Read(predicate.Stderr, providerjson.DrainReader)
	if err = errors.Join(stdoutErr, stderrErr, session.answer.sinkErr, runs.readFault(), questions.Fault()); err != nil {
		return nil, err
	}
	return session, nil
}

// acpRefusal is the acp-v1 refusal: the turn refusal, then a blank answer
// over every root text chunk.
func acpRefusal(input predicate.Input, session *acpSession) string {
	if refusal := acpTurnRefusal(input, session); refusal != "" {
		return refusal
	}
	if !session.answer.seen || !session.answer.nonblank {
		return outputcheck.Empty
	}
	return ""
}

// acpTurnRefusal rejects a sealed turn that failed, did not complete, or
// names another session, independent of how the answer is selected.
func acpTurnRefusal(input predicate.Input, session *acpSession) string {
	if refusal := outputcheck.SealRefusal(input.Seal); refusal != "" {
		return refusal
	}
	if err := session.completion(); err != nil {
		switch {
		case prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch):
			return outputcheck.Identity
		case errors.Is(err, errACPIncomplete):
			return outputcheck.Incomplete
		case errors.Is(err, errACPTurnFailed):
			return outputcheck.ProviderFailed + ": " + acpTerminalCode(session)
		default:
			return outputcheck.Malformed
		}
	}
	if !outputcheck.IdentityMatches(input, session.session) {
		return outputcheck.Identity
	}
	return ""
}

// acpTerminalCode is a bounded refusal suffix. Only a validated stop-reason
// token is copied; native error messages never enter the refusal.
func acpTerminalCode(session *acpSession) string {
	switch session.terminal {
	case acpTerminalNativeError:
		return "native_error"
	case acpTerminalUnacknowledged:
		return "configuration_unacknowledged"
	case acpTerminalStopped:
		return "stop_reason=" + session.stopReason
	case acpTerminalNone, acpTerminalEndTurn:
		return "incomplete"
	default:
		return "unknown"
	}
}

func acpDiagnostic(refusal string) outputdiagnostic.OutputDiagnostic {
	diagnostic := outputcheck.Diagnostic(refusal)
	if refusal == outputcheck.Incomplete {
		diagnostic.Message = "OpenCode ACP output did not contain the terminal response to the task prompt."
	}
	return diagnostic
}
