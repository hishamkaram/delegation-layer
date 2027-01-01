// Package draft holds what a person has typed and picked but not sent yet. It
// never drops a draft by itself.
package draft

import (
	"maps"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/attach/conversation/compose"
	"github.com/hishamkaram/delegation-layer/internal/task/unsent"
)

const (
	// maxText is as much as one saved message can hold. maxTotal bounds the
	// drafts of one task together, so that the task's folder can keep them.
	maxText  = 512 << 10
	maxTotal = 4 << 20
)

// Place names one draft. A draft for one use never turns into another by itself.
type Place struct {
	Task string
	unsent.Place
}

// At names the draft of a task that belongs to no question.
func At(task string, use unsent.Use) Place {
	return Place{Task: task, Place: unsent.Place{Use: use}}
}

type Store struct {
	tasks map[string]map[unsent.Place]compose.Answer
}

func New() *Store { return &Store{tasks: map[string]map[unsent.Place]compose.Answer{}} }

func (s *Store) At(place Place) compose.Answer { return s.tasks[place.Task][place.Place] }

// Room is how many bytes of text the draft may have.
func (s *Store) Room(place Place) int {
	room := maxTotal
	for other, draft := range s.tasks[place.Task] {
		if other != place.Place {
			room -= len(draft.Text)
		}
	}
	return max(0, min(maxText, room))
}

func (s *Store) Put(place Place, draft compose.Answer) {
	if draft.Text == "" && len(draft.Picked) == 0 {
		delete(s.tasks[place.Task], place.Place)
		return
	}
	if s.tasks[place.Task] == nil {
		s.tasks[place.Task] = map[unsent.Place]compose.Answer{}
	}
	s.tasks[place.Task][place.Place] = draft
}

// Drop drops the drafts of one task that were written in such places.
func (s *Store) Drop(task string, in func(unsent.Place) bool) {
	maps.DeleteFunc(s.tasks[task], func(place unsent.Place, _ compose.Answer) bool { return in(place) })
}

// Of lists the drafts of one task, in no particular order.
func (s *Store) Of(task string) []unsent.Draft {
	var drafts []unsent.Draft
	for place, draft := range s.tasks[task] {
		drafts = append(drafts, unsent.Draft{Place: place, Picked: draft.Picked, Text: draft.Text})
	}
	return drafts
}

// Replace sets all drafts of one task.
func (s *Store) Replace(task string, drafts []unsent.Draft) {
	delete(s.tasks, task)
	for _, draft := range drafts {
		s.Put(Place{Task: task, Place: draft.Place}, compose.Answer{Picked: draft.Picked, Text: draft.Text})
	}
}

// Questions lists the questions of one task that have a draft, oldest first.
func (s *Store) Questions(task string) []uint64 {
	var questions []uint64
	for place := range s.tasks[task] {
		if place.Use == unsent.Answer {
			questions = append(questions, place.Question)
		}
	}
	slices.Sort(questions)
	return slices.Compact(questions)
}

// Parts is how many parts the answer to one question has at least.
func (s *Store) Parts(task string, question uint64) int {
	parts := 0
	for place := range s.tasks[task] {
		if place.Use == unsent.Answer && place.Question == question {
			parts = max(parts, place.Part+1)
		}
	}
	return parts
}
