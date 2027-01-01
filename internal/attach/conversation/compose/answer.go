// Package compose turns what a person picked and typed into one message for a
// task. The task still decides whether it takes the message.
package compose

import (
	"slices"
	"strings"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
)

// Answer is what a person has picked and typed for one question so far. The
// zero Answer leaves the question open.
type Answer struct {
	// Picked holds positions in the question's choices, in rising order.
	Picked []int
	Text   string
}

// Choices lists what the question offers. An option that has no separate value
// is answered by its own text.
func Choices(question taskinteraction.InteractionQuestion) []choice.Choice {
	if len(question.Choices) > 0 {
		return question.Choices
	}
	offered := make([]choice.Choice, len(question.Options))
	for index, option := range question.Options {
		offered[index] = choice.Choice{Label: option, Value: option}
	}
	return offered
}

// Pick selects one choice, or takes it back if it was selected. A question with
// one answer keeps only the last choice, and drops typed text for it.
func (a Answer) Pick(question taskinteraction.InteractionQuestion, position int) Answer {
	if position < 0 || position >= len(Choices(question)) {
		return a
	}
	if !question.Multiple {
		return Answer{Picked: []int{position}}
	}
	picked := slices.Clone(a.Picked)
	if index := slices.Index(picked, position); index >= 0 {
		picked = slices.Delete(picked, index, index+1)
	} else {
		picked = append(picked, position)
		slices.Sort(picked)
	}
	a.Picked = picked
	return a
}

// Type sets the typed text. A question with one answer drops its choice for it.
func (a Answer) Type(question taskinteraction.InteractionQuestion, text string) Answer {
	a.Text = text
	if !question.Multiple && strings.TrimSpace(text) != "" {
		a.Picked = nil
	}
	return a
}

// Empty reports that nothing was picked or typed.
func (a Answer) Empty() bool { return len(a.Picked) == 0 && strings.TrimSpace(a.Text) == "" }

// values lists what is sent. A person sees only labels, so text that names one
// choice by its label means that choice.
func (a Answer) values(question taskinteraction.InteractionQuestion) []string {
	offered := Choices(question)
	values := []string{}
	for _, position := range a.Picked {
		// A kept answer comes from a file, which may not fit the question.
		if position < len(offered) {
			values = append(values, offered[position].Value)
		}
	}
	if typed := strings.TrimSpace(a.Text); typed != "" {
		if value := named(offered, typed); !slices.Contains(values, value) {
			values = append(values, value)
		}
	}
	return values
}

func named(offered []choice.Choice, typed string) string {
	value, found := typed, 0
	for _, option := range offered {
		if option.Label == typed {
			value = option.Value
			found++
		}
	}
	if found > 1 {
		return typed
	}
	return value
}

// Check says why the answer cannot be sent yet. An optional question may stay
// empty.
func Check(question taskinteraction.InteractionQuestion, answer Answer) error {
	if answer.Empty() && question.Optional {
		return nil
	}
	return question.Accepts(answer.values(question))
}
