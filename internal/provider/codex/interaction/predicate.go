package interaction

import (
	"encoding/json"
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

const CurrentContract = "codex app-server stdio v3: one root thread and turn; exact session identity; final root agent message selected by offset and streamed from sealed evidence; completed root turn; zero exit; fatal native errors remain fatal, explicit transient retries require successful completion; selected control duplicates reject while opaque tool payloads are discarded; clarification input is bounded and never authorizes tools; steering acknowledgement is not compliance; a method with an id is a request: only the clarification request is processed and every other is denied by id even when it is named like a notification, a clarification request without an id is a fault, and an id that is not a string or number is a fault; unrecognized notifications without an id are ignored and cannot imply completion or approval; interaction journal sealed alongside stdout and stderr\n"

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
	// interactionCurrent is interactive-v3: record capture; a method with an
	// id is a request, and unhandled notifications without one are ignored.
	Current
)

func Revisions() []Revision { return []Revision{Historical, Strict, Current} }

func (r Revision) Reference(mode string) predicateref.PredicateRef {
	switch r {
	case Historical:
		return HistoricalReference(mode)
	case Strict:
		return StrictReference(mode)
	case Current:
		return CurrentReference(mode)
	}
	return predicateref.PredicateRef{}
}

func (r Revision) UsesRecordCapture() bool { return r != Historical }

func (r Revision) ignoresUnidentifiedNotifications() bool { return r == Current }

// classifiesEnvelopesByID makes a method envelope with an id a request even
// when its name equals a notification the parser handles.
func (r Revision) classifiesEnvelopesByID() bool { return r == Current }

// recoversFrom returns the one earlier revision this revision may assess.
func (r Revision) recoversFrom() (Revision, bool) {
	switch r {
	case Strict:
		return Historical, true
	case Current:
		return Strict, true
	case Historical:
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
	contract := CurrentContract
	if mode == cxcontract.UnrestrictedMode {
		contract += "Native thread/start and thread/resume request sandbox danger-full-access with approvalPolicy never; thread setup must confirm sandbox type dangerFullAccess before any turn starts.\n"
	}
	return predicateref.PredicateRef{Adapter: cxcontract.Provider, Mode: mode, Version: "interactive-v3", SHA256: taskdigest.ComputeSHA256([]byte(contract + mode + "\n"))}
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
	p := &appServerProtocol{expected: input.ExpectedSession, phase: 1, requests: map[string]json.RawMessage{}, steering: map[string]bool{}, replay: true}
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
