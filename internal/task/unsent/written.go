// Package unsent defines what a terminal keeps of a person's own writing for
// one task until the task has it. It is no evidence about the task: nothing
// that decides about the task reads it.
package unsent

import (
	"slices"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// Use says what a text is for.
type Use string

const (
	Guidance Use = "guidance"
	Answer   Use = "answer"
	Brief    Use = "brief"
	Budget   Use = "budget"
)

// Place names one draft of a task. An answer also has the sequence of its
// question and the position of one part of that question.
type Place struct {
	Use      Use    `json:"use"`
	Question uint64 `json:"question_sequence,omitempty"`
	Part     int    `json:"part,omitempty"`
}

type Draft struct {
	Place
	// Picked holds positions in the question's choices.
	Picked []int  `json:"picked,omitempty"`
	Text   string `json:"text,omitempty"`
}

// Letter is a message whose save has not been settled. Saving it again under
// its own ID never makes a second message.
type Letter struct {
	Message taskinteraction.InteractionMessage `json:"message"`
	// Question is the sequence of the question that a reply answers.
	Question uint64 `json:"question_sequence,omitempty"`
	// Drafts are what the message was made from. They are kept here and not as
	// drafts of the task until the message is settled.
	Drafts []Draft `json:"drafts,omitempty"`
}

// From reports that the message was written in this place.
func (l Letter) From(place Place) bool {
	return l.Question == 0 && place.Use == Guidance || l.Question != 0 && place.Use == Answer && place.Question == l.Question
}

// Start is a continuation that has not been settled. Starting it again under
// its own ID never makes a second task. Its brief and its budget are no drafts
// until then.
type Start struct {
	TaskID string `json:"task_id"`
	Brief  string `json:"brief,omitempty"`
	// Guided means that the brief was written as guidance.
	Guided bool   `json:"guided,omitempty"`
	Budget string `json:"budget"`
}

// Drafts are what the start was made from.
func (s Start) Drafts() []Draft {
	drafts := []Draft{{Place: Place{Use: Budget}, Text: s.Budget}}
	if s.Brief != "" {
		drafts = append(drafts, Draft{Place: briefPlace(s.Guided), Text: s.Brief})
	}
	return drafts
}

// From reports that the start was written in this place.
func (s Start) From(place Place) bool { return place.Use == Budget || place == briefPlace(s.Guided) }

func briefPlace(guided bool) Place {
	if guided {
		return Place{Use: Guidance}
	}
	return Place{Use: Brief}
}

// Written is everything kept for one task. Each place has at most one draft.
type Written struct {
	Drafts []Draft `json:"drafts,omitempty"`
	Letter *Letter `json:"letter,omitempty"`
	Start  *Start  `json:"start,omitempty"`
}

func (w Written) Empty() bool { return len(w.Drafts) == 0 && w.Letter == nil && w.Start == nil }

// Unclear reports that a message or a start may or may not have worked.
func (w Written) Unclear() bool { return w.Letter != nil || w.Start != nil }

// At returns the draft of one place, or nil.
func (w Written) At(place Place) *Draft {
	for index := range w.Drafts {
		if w.Drafts[index].Place == place {
			return &w.Drafts[index]
		}
	}
	return nil
}

// Hides reports that a letter or a start was written in this place. A person
// cannot write there until it is settled.
func (w Written) Hides(place Place) bool {
	return w.Letter != nil && w.Letter.From(place) || w.Start != nil && w.Start.From(place)
}

// NextBrief is where the brief of the next task is written. Guidance that the
// task did not live to receive serves as one until there is another. It stays in
// its place, so that it is guidance again if no task starts.
func (w Written) NextBrief() Place {
	brief, guidance := briefPlace(false), briefPlace(true)
	if w.Start != nil || w.Letter != nil && w.Letter.From(guidance) || w.At(brief) != nil || w.At(guidance) == nil {
		return brief
	}
	return guidance
}

// Shown is what a person sees in a place: what was sent from there until that is
// settled, and the draft otherwise.
func (w Written) Shown(place Place) Draft {
	switch {
	case w.Letter != nil && w.Letter.From(place):
		w.Drafts = w.Letter.Drafts
	case w.Start != nil && place.Use == Brief:
		return Draft{Place: place, Text: w.Start.Brief}
	case w.Start != nil && place.Use == Budget:
		return Draft{Place: place, Text: w.Start.Budget}
	}
	if draft := w.At(place); draft != nil {
		return *draft
	}
	return Draft{Place: place}
}

// Equal ignores the order of the drafts.
func (w Written) Equal(other Written) bool {
	return len(w.Drafts) == len(other.Drafts) && equal(w.Letter, other.Letter) && equal(w.Start, other.Start) &&
		!slices.ContainsFunc(w.Drafts, func(draft Draft) bool { return !equal(&draft, other.At(draft.Place)) })
}

func (d Draft) same(other Draft) bool {
	return d.Place == other.Place && d.Text == other.Text && slices.Equal(d.Picked, other.Picked)
}

// An ID stands for everything that was fixed with it.
func (l Letter) same(other Letter) bool { return l.Message.ID == other.Message.ID }

func (s Start) same(other Start) bool { return s.TaskID == other.TaskID }

type part[T any] interface{ same(other T) bool }

func equal[T part[T]](one, other *T) bool {
	return one == other || one != nil && other != nil && (*one).same(*other)
}
