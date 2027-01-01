package acp

import (
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider/acp/stdoutline"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/acp/answer"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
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
	contractVersion = "acp-interactive-v1"
	// contractTemplate is immutable: sealed tasks name its digest.
	contractTemplate = `{"adapter":"antigravity:print","mode":%q,"version":"acp-interactive-v1","native":"Antigravity ACP JSON-RPC 2.0 stdio agent launched as agy acp","permissions":"the session mode is plan for read-only and accept-edits for workspace-write; Antigravity owns settings, MCP servers, plugins, skills, authentication and native policy; the client advertises form elicitation only; every permission request is refused; every native request other than a permission request or question gets JSON-RPC -32601; an answered question grants no permission","requests":"setup requests have the integer IDs 1, 2, 3... and are sent one at a time: initialize with protocolVersion 1; session/new for a fresh task or session/resume of the exact recorded session for a continuation; session/set_config_option for mode, then an explicit model, then an explicit non-default effort; every answer must report the requested mode, the model name reported when the model was set, and the exact effort once set; a model ID that names another effort than the requested one is refused; then one session/prompt with the ID delegate-brief, and one session/prompt per guidance message with the ID delegate-steer- followed by its message ID, at most 1024; each prompt is one text block that holds a fixed header line, a blank line and the unmodified text","questions":"elicitation/create in form mode for the task session is shown to the requester; one in another mode gets JSON-RPC -32602 and any other that cannot be shown is declined, each with a diagnostic; at most 64 questions wait at once","events":"every frame is a JSON-RPC 2.0 object; every session/update, permission request and question names the task session; only agent_message_chunk text counts and other updates are advisory","end":"every prompt is answered at most once; the turn ends when no sent prompt waits for its answer, which in sealed output is the last successful prompt answer; a response after the end rejects and other later records are ignored; an error answer to guidance refuses only that message, unless no successful prompt answer follows it","answer":"all agent_message_chunk text from the brief to the end; after a prompt answer the next message starts a new section, and a message that is still open then stays whole in its section; the first section that begins before any prompt answer answers the caller and every other section answers guidance; blank sections are left out; one section is published byte-exact and several as delegate responses v1","success":"exit_code=0, sealed error empty, every successful prompt answer has stopReason end_turn, one matching session identity, and nonblank answer text","failure":"malformed JSON-RPC, an unexpected or duplicate response, a session mismatch, a missing resume capability, a JSON-RPC error to a setup request or to the brief, an unconfirmed option, any other stopReason, a prompt answer whose latest message is exactly one chunk that starts with line feed, U+26A0 and a space and ends with a line feed, a missing prompt answer, a blank answer, nonzero exit, start failure, or seal error rejects","usage":"the last successful prompt answer is exposed with unknown scope; absent counters stay null and malformed usage is ignored"}` + "\n"
)

// Reference returns the output contract of an interactive task in mode.
func Reference(mode string) predicateref.PredicateRef {
	if mode != agycontract.ModeReadOnly && mode != agycontract.ModeWorkspaceWrite {
		return predicateref.PredicateRef{}
	}
	return predicateref.PredicateRef{
		Adapter: agycontract.Provider, Mode: mode, Version: contractVersion,
		SHA256: taskdigest.ComputeSHA256(fmt.Appendf(nil, contractTemplate, mode)),
	}
}

type interpreter struct{ mode string }

// NewInterpreter returns the interpreter of interactive tasks in mode.
func NewInterpreter(mode string) predicate.Interpreter { return interpreter{mode: mode} }

func (i interpreter) Reference() predicateref.PredicateRef { return Reference(i.mode) }

func (i interpreter) Evaluate(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	if !input.Seal.Predicate.Equal(i.Reference()) || input.RequestedConfig.Permission != i.mode {
		return taskinterpretation.Interpretation{}, fmt.Errorf("%w: antigravity ACP predicate reference mismatch", taskfault.ErrIdentityMismatch)
	}
	if err := exitrecord.ValidateProviderExitRecord(&input.Seal); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if raw == nil || out == nil {
		return taskinterpretation.Interpretation{}, task.ErrEvidenceFault
	}
	run, fault, err := survey(input, raw)
	if err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if refusal := judge(input, run, fault); refusal != "" {
		return rejected(input.Seal, refusal, fault, run), nil
	}
	if err = publish(input, raw, run, out); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	return taskinterpretation.Interpretation{
		Verdict:     task.VerdictCommitted,
		Session:     &tasksession.SessionIdentity{Provider: agycontract.Provider, ConversationID: run.session},
		Usage:       run.usage.Records(taskusage.UsageReliabilityReported),
		Diagnostics: run.warnings(),
	}, nil
}

// survey reads the sealed output as the live run did. That run sealed an error if
// an answer came after the end of its turn and ignored everything else there, so
// the last answer in a clean output is the end. A run that failed has none.
func survey(input predicate.Input, raw predicate.Evidence) (run *protocol, fault, err error) {
	run, fault, err = replay(input, raw, math.MaxUint64, &answer.Text{})
	var failure *turnError
	if err != nil || input.Seal.Error != "" || run.answeredAt == (stdoutline.Location{}) || errors.As(fault, &failure) {
		return run, fault, err
	}
	return replay(input, raw, run.answeredAt.Line, &answer.Text{})
}

func publish(input predicate.Input, raw predicate.Evidence, surveyed *protocol, out io.Writer) error {
	text, err := answer.Publish(out, surveyed.text.Sections())
	if err != nil {
		return err
	}
	_, fault, err := replay(input, raw, surveyed.answeredAt.Line, text)
	if err != nil {
		return err
	}
	if fault != nil {
		return fmt.Errorf("%w: a second reading of the same output differs", task.ErrEvidenceFault)
	}
	return text.Close()
}

// replay reads the first records of the sealed output through the live
// protocol. fault is what the protocol refused; err is a failure to read the
// evidence or to publish.
func replay(input predicate.Input, raw predicate.Evidence, records uint64, text *answer.Text) (run *protocol, fault, err error) {
	run, err = newReducer(input.RequestedConfig, input.ExpectedSession)
	if err != nil {
		return nil, nil, err
	}
	// The first request is the only one that no output precedes.
	run.text, run.replay, run.prompts.Replay, run.phase, run.request = text, true, true, initializing, 1
	stdoutErr := raw.Read(predicate.Stdout, func(reader io.Reader) error {
		visitErr, readErr := providerjson.ReadRecords(reader, func(value providerjson.Value, _ uint64) error {
			if fault == nil && run.at.Line < records {
				_, fault = run.ReceiveRecord(value)
			}
			return nil
		})
		return errors.Join(visitErr, readErr)
	})
	if fault == nil {
		fault = run.Complete()
	}
	return run, fault, errors.Join(stdoutErr, text.SinkErr(), raw.Read(predicate.Stderr, providerjson.DrainReader))
}

var _ predicate.Interpreter = interpreter{}
