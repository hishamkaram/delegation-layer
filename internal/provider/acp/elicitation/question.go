package elicitation

import (
	"fmt"
	"strings"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// Questions shows the form as Delegate questions, one for each field and in the
// same order. Everything the provider said about a field is in its text. A
// default is shown there and never sent on its own.
func (f Form) Questions() []taskinteraction.InteractionQuestion {
	questions := make([]taskinteraction.InteractionQuestion, len(f.Fields))
	for index, field := range f.Fields {
		questions[index] = field.question()
	}
	if len(questions) > 0 {
		questions[0].Text = joinLines(f.Intro, questions[0].Text)
	}
	return questions
}

func (f Field) question() taskinteraction.InteractionQuestion {
	question := taskinteraction.InteractionQuestion{
		ID: f.Key, Text: f.text(), Multiple: f.Kind == Several, FreeText: f.Kind == Text, Optional: !f.Required || f.mayBeEmpty(),
		MinChoices: f.Limit.Min, MaxChoices: f.Limit.Max,
	}
	valued := false
	for _, option := range f.Options {
		question.Options = append(question.Options, option.Label)
		valued = valued || option.Label != option.Value
	}
	if valued {
		question.Options, question.Choices = nil, f.choices()
	}
	return question
}

func (f Field) text() string {
	title, description := strings.TrimSpace(f.Title), strings.TrimSpace(f.Description)
	lines := []string{title, description}
	if title != "" && description != "" && title != description {
		lines = []string{title + ": " + description}
	}
	for _, option := range f.Options {
		if note := strings.TrimSpace(option.Description); note != "" && note != option.Label {
			lines = append(lines, option.Label+": "+note)
		}
	}
	if f.Limit.Min > 0 {
		lines = append(lines, fmt.Sprintf("Choose at least %d.", f.Limit.Min))
	}
	if f.Limit.Max > 0 {
		lines = append(lines, fmt.Sprintf("Choose at most %d.", f.Limit.Max))
	}
	if len(f.Default) > 0 {
		lines = append(lines, "Suggested answer: "+strings.Join(f.labels(f.Default), ", "))
	}
	if text := joinLines(lines...); text != "" {
		return text
	}
	return f.Key
}

// labels names chosen values as a person sees them.
func (f Field) labels(values []string) []string {
	labels := make([]string, len(values))
	for index, value := range values {
		labels[index] = value
		for _, option := range f.Options {
			if option.Value == value {
				labels[index] = option.Label
			}
		}
	}
	return labels
}
