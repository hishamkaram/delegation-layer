package turn

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/internal/event"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/internal/framing"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/internal/session"
)

type semanticFault struct{ reason string }

type State struct {
	taskID      string
	expected    tasksession.SessionExpectation
	recorded    *tasksession.SessionIdentity
	identity    *tasksession.SessionIdentity
	sessionID   string
	sessionSeen bool
	resultSeen  bool
	answerNonWS bool
	semantic    *semanticFault

	writeErr error
	write    func(string) error
}

func New(taskID string, expected tasksession.SessionExpectation, recorded *tasksession.SessionIdentity, write func(string) error) *State {
	return &State{taskID: taskID, expected: expected, recorded: recorded, write: write}
}

func (s *State) latch(reason string) {
	if s.semantic == nil {
		s.semantic = &semanticFault{reason: reason}
	}
}

func (s *State) apply(e event.Event) bool {
	if s.semantic != nil {
		return false
	}
	if e.TaskID != s.taskID {
		s.latch("task_identity_mismatch")
		return false
	}
	switch e.Type {
	case "session":
		return s.applySession(e)
	case "answer_chunk":
		return s.applyAnswer(e)
	case "result":
		return s.applyResult(e)
	default:
		s.latch("malformed_output")
		return false
	}
}

func (s *State) applySession(e event.Event) bool {
	if !session.ValidID(e.SessionID) || !s.sessionMatches(e.SessionID) {
		s.latch("session_identity_mismatch")
		return false
	}
	if s.sessionSeen && e.SessionID != s.sessionID {
		s.latch("session_identity_mismatch")
		return false
	}
	if s.resultSeen {
		s.latch("event_after_result")
		return false
	}
	if s.sessionSeen {
		s.latch("duplicate_session")
		return false
	}
	s.sessionSeen, s.sessionID = true, e.SessionID
	s.identity = &tasksession.SessionIdentity{Provider: fakeprovider.Provider, ConversationID: e.SessionID}
	return true
}

func (s *State) applyAnswer(e event.Event) bool {
	if s.resultSeen {
		s.latch("event_after_result")
		return false
	}
	if strings.IndexFunc(e.Text, func(r rune) bool { return !unicode.IsSpace(r) }) >= 0 {
		s.answerNonWS = true
	}
	if s.write != nil && s.writeErr == nil {
		s.writeErr = s.write(e.Text)
	}
	return false
}

func (s *State) applyResult(e event.Event) bool {
	if !session.ValidID(e.SessionID) || !s.sessionMatches(e.SessionID) || !s.sessionSeen || e.SessionID != s.sessionID {
		s.latch("session_identity_mismatch")
		return false
	}
	if s.resultSeen {
		s.latch("event_after_result")
		return false
	}
	s.resultSeen = true
	if !e.Success {
		s.latch("provider_failure")
	}
	return false
}

func (s *State) sessionMatches(id string) bool {
	if s.expected.Required && s.expected.ID != id {
		return false
	}
	if s.recorded != nil && (s.recorded.Provider != fakeprovider.Provider || s.recorded.ConversationID != id) {
		return false
	}
	return true
}

func (s *State) refusal(seal *exitrecord.ProviderExitRecord, stderrError bool) string {
	switch {
	case seal.InvocationState == exitrecord.InvocationStartFailed:
		return "start_failed: " + seal.Error
	case seal.Error != "":
		return "capture_error: " + seal.Error
	case seal.ExitCode != 0:
		return fmt.Sprintf("provider_exit: %d", seal.ExitCode)
	case stderrError:
		return "stderr_error"
	case s.semantic != nil:
		return s.semantic.reason
	case !s.sessionSeen:
		return "missing_session"
	case !s.resultSeen:
		return "missing_result"
	case !s.answerNonWS:
		return "empty_answer"
	default:
		return ""
	}
}

func (state *State) Interpret(seal *exitrecord.ProviderExitRecord, stderrError bool) taskinterpretation.Interpretation {
	refusal := state.refusal(seal, stderrError)
	result := taskinterpretation.Interpretation{}
	if state.identity != nil {
		identity := *state.identity
		result.Session = &identity
	}
	if refusal != "" {
		result.Verdict = task.VerdictRejected
		result.Refusal = refusal
		return result
	}
	result.Verdict = task.VerdictCommitted
	return result
}

func (state *State) WriteError() error { return state.writeErr }

func (state *State) Scanner(observe func(tasksession.SessionIdentity)) framing.Scanner {
	return framing.New(func(frame []byte) {
		if frame == nil {
			state.latch("malformed_output")
			return
		}
		e, err := event.Decode(frame)
		if err != nil {
			state.latch("malformed_output")
			return
		}
		if state.apply(e) && observe != nil && state.identity != nil {
			observe(*state.identity)
		}
	}, func() bool { return state.semantic != nil })
}
