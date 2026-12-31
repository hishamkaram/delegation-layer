package interaction

import (
	"errors"
	"io"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	cxanswer "github.com/hishamkaram/delegation-layer/internal/provider/codex/answer"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxoutcome "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/outcome"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

const interactionContract = "codex app-server stdio v1: one root thread and turn; exact session identity; final root agent message; completed root turn; zero exit; fatal native errors remain fatal, explicit transient retries require successful completion; duplicate JSON keys and incomplete streams reject; clarification never authorizes tools; steering acknowledgement is not compliance; interaction journal sealed alongside stdout and stderr\n"

const strictInteractionContract = "codex app-server stdio v2: one root thread and turn; exact session identity; final root agent message selected by offset and streamed from sealed evidence; completed root turn; zero exit; fatal native errors remain fatal, explicit transient retries require successful completion; selected control duplicates reject while opaque tool payloads are discarded; clarification input is bounded and never authorizes tools; steering acknowledgement is not compliance; unknown lifecycle/control requests cannot imply completion or approval; interaction journal sealed alongside stdout and stderr\n"

const tolerantInteractionContract = "codex app-server stdio v3: one root thread and turn; exact session identity; final root agent message selected by offset and streamed from sealed evidence; completed root turn; zero exit; fatal native errors remain fatal, explicit transient retries require successful completion; selected control duplicates reject while opaque tool payloads are discarded; clarification input is bounded and never authorizes tools; steering acknowledgement is not compliance; a method with an id is a request: only the clarification request is processed and every other is denied by id even when it is named like a notification, a clarification request without an id is a fault, and an id that is not a string or number is a fault; unrecognized notifications without an id are ignored and cannot imply completion or approval; interaction journal sealed alongside stdout and stderr\n"

const CurrentContract = "codex app-server stdio v4: the request, lifecycle, identity, clarification and evidence rules of v3; guidance is sent with its Delegate message id and is acknowledged only when Codex returns that id in a completed user message on the root thread and turn; acceptance of the request alone proves nothing, a refusal keeps the native reason, and guidance that never returns stays unconfirmed; returned guidance divides the turn: the last root agent message that is not commentary is always an answer, and the last such message before returned guidance is also an answer when its phase is final_answer or partial_answer; a nonblank message without a phase that guidance and a later message left out is reported by its location; one answer is published byte-exact and several are published in order as result sections, at least one of them nonblank; a null phase or client id means absent; usage adds every increase of the native running totals for the root turn, starting from zero, and unreadable usage never changes the verdict; model, effort and sandbox are requested on the thread and confirmed before the task is sent; a failed turn whose terminal native error is unauthorized or carries HTTP status 401 reports a sign-in failure\n"

// interactionRevision names one frozen Codex interactive predicate. It is the
// only place that maps a predicate to its parsing behavior, so live capture,
// profile reconstruction, replay, and recovery cannot disagree.
type Revision uint8

const (
	// interactionHistorical is interactive-v1: whole-line framing.
	Historical Revision = iota
	// interactionStrict is interactive-v2: record capture; any unhandled
	// thread/, turn/, item/, or serverRequest/ notification is a fault.
	Strict
	// Tolerant is interactive-v3: record capture; a method with an id is a
	// request, and unhandled notifications without one are ignored.
	Tolerant
	// Current is interactive-v4: Tolerant, and it keeps everything an ordinary
	// exec task keeps.
	Current
)

func Revisions() []Revision { return []Revision{Historical, Strict, Tolerant, Current} }

func (r Revision) Reference(mode string) predicateref.PredicateRef {
	switch r {
	case Historical:
		return HistoricalReference(mode)
	case Strict:
		return StrictReference(mode)
	case Tolerant:
		return TolerantReference(mode)
	case Current:
		return CurrentReference(mode)
	}
	return predicateref.PredicateRef{}
}

func (r Revision) UsesRecordCapture() bool { return r != Historical }

func (r Revision) ignoresUnidentifiedNotifications() bool { return r == Tolerant || r == Current }

// classifiesEnvelopesByID makes a method envelope with an id a request even
// when its name equals a notification the parser handles.
func (r Revision) classifiesEnvelopesByID() bool { return r == Tolerant || r == Current }

// matchesExec reports whether the revision keeps what an ordinary exec task
// keeps: proven delivery, every answer, usage, confirmed settings and the
// sign-in failure.
func (r Revision) matchesExec() bool { return r == Current }

// recoversFrom returns the one earlier revision this revision may assess.
func (r Revision) recoversFrom() (Revision, bool) {
	switch r {
	case Strict:
		return Historical, true
	case Tolerant:
		return Strict, true
	case Historical, Current:
		return 0, false
	}
	return 0, false
}

func RevisionOf(reference predicateref.PredicateRef, mode string) (Revision, bool) {
	for _, revision := range Revisions() {
		if reference.Equal(revision.Reference(mode)) {
			return revision, true
		}
	}
	return 0, false
}

type interactionInterpreter struct {
	mode     string
	revision Revision
}

func CurrentReference(mode string) predicateref.PredicateRef {
	return fullAccessReference("interactive-v4", CurrentContract, mode)
}

func TolerantReference(mode string) predicateref.PredicateRef {
	return fullAccessReference("interactive-v3", tolerantInteractionContract, mode)
}

// fullAccessReference names a contract that also covers unrestricted tasks.
func fullAccessReference(version, contract, mode string) predicateref.PredicateRef {
	if mode == cxcontract.UnrestrictedMode {
		contract += "Native thread/start and thread/resume request sandbox danger-full-access with approvalPolicy never; thread setup must confirm sandbox type dangerFullAccess before any turn starts.\n"
	}
	return predicateref.PredicateRef{Adapter: cxcontract.Provider, Mode: mode, Version: version, SHA256: taskdigest.ComputeSHA256([]byte(contract + mode + "\n"))}
}

func StrictReference(mode string) predicateref.PredicateRef {
	return predicateref.PredicateRef{Adapter: cxcontract.Provider, Mode: mode, Version: "interactive-v2", SHA256: taskdigest.ComputeSHA256([]byte(strictInteractionContract + mode + "\n"))}
}

func HistoricalReference(mode string) predicateref.PredicateRef {
	return predicateref.PredicateRef{Adapter: cxcontract.Provider, Mode: mode, Version: "interactive-v1", SHA256: taskdigest.ComputeSHA256([]byte(interactionContract + mode + "\n"))}
}

func NewInterpreter(mode string) predicate.Interpreter {
	return interactionInterpreter{mode: mode, revision: Current}
}

func NewTolerantInterpreter(mode string) predicate.Interpreter {
	return interactionInterpreter{mode: mode, revision: Tolerant}
}

func NewStrictInterpreter(mode string) predicate.Interpreter {
	return interactionInterpreter{mode: mode, revision: Strict}
}

func NewHistoricalInterpreter(mode string) predicate.Interpreter {
	return interactionInterpreter{mode: mode, revision: Historical}
}

func (v interactionInterpreter) Reference() predicateref.PredicateRef {
	return v.revision.Reference(v.mode)
}

func (v interactionInterpreter) Evaluate(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	if v.revision.UsesRecordCapture() {
		return evaluateCurrentInteraction(v, input, raw, out)
	}
	return v.evaluateHistorical(input, raw, out)
}

func (v interactionInterpreter) evaluateHistorical(input predicate.Input, raw predicate.Evidence, out io.Writer) (taskinterpretation.Interpretation, error) {
	if !input.Seal.Predicate.Equal(v.Reference()) {
		return taskinterpretation.Interpretation{}, taskfault.ErrIdentityMismatch
	}
	if err := exitrecord.ValidateProviderExitRecord(&input.Seal); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if raw == nil || out == nil {
		return taskinterpretation.Interpretation{}, task.ErrEvidenceFault
	}
	p := newReplayProtocol(input.ExpectedSession, v.revision)
	var semantic error
	readErr := raw.Read(predicate.Stdout, func(r io.Reader) error {
		var err error
		semantic, err = providerjson.ReadJSONL(r, cxcontract.MaxEventLineBytes, func(line []byte) error { _, e := p.Receive(line); return e })
		return err
	})
	if err := errors.Join(readErr, raw.Read(predicate.Stderr, providerjson.DrainReader)); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	if refusal := cxoutcome.SealRefusal(input.Seal); refusal != "" {
		return cxoutcome.Rejected(refusal), nil
	}
	if !interactionStreamComplete(semantic, p.Complete()) {
		return cxoutcome.Rejected(cxoutcome.Incomplete), nil
	}
	if !cxoutcome.IdentityMatches(input, p.threadID) {
		return cxoutcome.Rejected(cxoutcome.Identity), nil
	}
	if strings.TrimSpace(p.final) == "" {
		return cxoutcome.Rejected(cxoutcome.Empty), nil
	}
	if err := cxanswer.Write(out, []byte(p.final)); err != nil {
		return taskinterpretation.Interpretation{}, err
	}
	return taskinterpretation.Interpretation{Verdict: task.VerdictCommitted, Session: &tasksession.SessionIdentity{Provider: cxcontract.Provider, ConversationID: p.threadID}}, nil
}

func interactionStreamComplete(semantic, completion error) bool {
	return semantic == nil && completion == nil
}
