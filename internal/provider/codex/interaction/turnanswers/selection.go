// Package turnanswers decides which agent messages of one Codex turn are its
// answers.
//
// Without guidance a turn has one answer: its last message that is not
// commentary. Guidance that enters the turn can make Codex answer again. An
// answer completed before that point is kept only when Codex marked it as
// answer text, because an unmarked message there can be progress text: Codex
// interrupts the model as soon as guidance arrives, so no event tells the two
// apart. Leaving one out is reported. Drop that exception once Codex marks
// every message.
package turnanswers

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/provider/answers"
	cxanswer "github.com/hishamkaram/delegation-layer/internal/provider/codex/answer"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
)

// Phases Codex gives its agent messages. An empty phase means unknown.
const (
	commentary    = "commentary"
	partialAnswer = "partial_answer"
	finalAnswer   = "final_answer"
)

// IsAnswer reports whether a message with this phase can be an answer.
func IsAnswer(phase string) bool { return phase != commentary }

// Message locates one completed agent message in the sealed output. Line is
// the one-based line of its record.
type Message struct {
	Line     uint64
	Start    int64
	End      int64
	Phase    string
	Nonblank bool
}

func (m Message) marked() bool { return m.Phase == finalAnswer || m.Phase == partialAnswer }

// candidate is a possible answer. guided means guidance came before it, and
// passed means guidance came after it while it stayed the last message.
type candidate struct {
	message Message
	guided  bool
	passed  bool
}

// Selection holds only locations, never answer text. Guidance is bounded by
// its tracker, and each guidance message keeps at most one earlier answer.
type Selection struct {
	kept    []candidate
	last    *candidate
	leftOut *Message // the first unmarked message that guidance left out
	guided  bool
}

// Complete adds a finished message. Within a segment the last one wins.
func (s *Selection) Complete(message Message) {
	if !IsAnswer(message.Phase) {
		return
	}
	if s.last != nil && s.last.passed && s.last.message.Nonblank && s.leftOut == nil {
		s.leftOut = &s.last.message
	}
	s.last = &candidate{message: message, guided: s.guided}
}

// Guidance starts a new segment because a guidance message entered the turn.
func (s *Selection) Guidance() {
	switch {
	case s.last == nil:
	case s.last.message.marked():
		s.kept = append(s.kept, *s.last)
		s.last = nil
	default:
		s.last.passed = true
	}
	s.guided = true
}

// Diagnostics locates the first message that was left out although it may have
// been an answer. It copies no provider text.
func (s *Selection) Diagnostics() []outputdiagnostic.OutputDiagnostic {
	if s.leftOut == nil {
		return nil
	}
	return []outputdiagnostic.OutputDiagnostic{{
		Code: "possible_answer_omitted",
		Message: fmt.Sprintf("Codex completed a message before guidance without saying whether it was an answer or progress, so the result leaves it out. "+
			"The first such message is on line %d of the task's raw stdout.", s.leftOut.Line),
		Event:  s.leftOut.Line,
		Offset: s.leftOut.Start,
	}}
}

// Answers returns the selected answers in order. The first one answers the
// brief. ok is false when none of them has any text.
func (s *Selection) Answers() (spans []cxanswer.Span, ok bool) {
	selected := s.kept
	if s.last != nil {
		selected = append(selected[:len(selected):len(selected)], *s.last)
	}
	for index, answer := range selected {
		origin := answers.Caller
		if index > 0 && answer.guided {
			origin = answers.Guidance
		}
		spans = append(spans, cxanswer.Span{Start: answer.message.Start, End: answer.message.End, Origin: origin})
		ok = ok || answer.message.Nonblank
	}
	return spans, ok
}
