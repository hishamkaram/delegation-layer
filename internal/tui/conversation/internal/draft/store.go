// Package draft keeps what a person has typed and picked but not sent yet, in
// memory only. It never drops a draft by itself.
package draft

import (
	"github.com/hishamkaram/delegation-layer/internal/attach/conversation/compose"
)

const (
	// maxText is as much as one saved message can hold. maxTotal bounds the
	// drafts of all tasks together.
	maxText  = 512 << 10
	maxTotal = 4 << 20
)

// Use says what a text is for. A draft for one use never turns into another by
// itself.
type Use uint8

const (
	Guidance Use = iota
	Answer
	Brief
	Budget
)

// Place names one draft. An answer also has the sequence of the question that
// it is for, and the position of one part of that question.
type Place struct {
	Task     string
	Use      Use
	Question uint64
	Part     int
}

type Store struct {
	drafts map[Place]compose.Answer
	total  int
}

func New() *Store { return &Store{drafts: map[Place]compose.Answer{}} }

func (s *Store) At(place Place) compose.Answer { return s.drafts[place] }

// Room is how many bytes of text the draft may have.
func (s *Store) Room(place Place) int {
	return min(maxText, maxTotal-s.total+len(s.drafts[place].Text))
}

func (s *Store) Put(place Place, draft compose.Answer) {
	s.total += len(draft.Text) - len(s.drafts[place].Text)
	if draft.Text == "" && len(draft.Picked) == 0 {
		delete(s.drafts, place)
		return
	}
	s.drafts[place] = draft
}

// ClearAnswer drops every part of the answer to one question.
func (s *Store) ClearAnswer(task string, question uint64) {
	for place := range s.drafts {
		if place.Task == task && place.Use == Answer && place.Question == question {
			s.Put(place, compose.Answer{})
		}
	}
}
