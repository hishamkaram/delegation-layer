// Package questions reads the questions Codex asks through its native input
// request, within Delegate's limits.
package questions

import (
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// Parse returns the questions in order. A question without options, or one that
// allows another answer, accepts free text.
func Parse(value providerjson.Value) ([]taskinteraction.InteractionQuestion, error) {
	var questions []taskinteraction.InteractionQuestion
	err := value.Array(func(value providerjson.Value) error {
		if len(questions) >= cxcontract.MaxInteractionQuestions {
			return taskinteraction.ErrInteractionRequest
		}
		question, err := parseQuestion(value)
		if err != nil {
			return err
		}
		questions = append(questions, question)
		return nil
	})
	return questions, err
}

func parseQuestion(value providerjson.Value) (taskinteraction.InteractionQuestion, error) {
	fields, err := value.Object("id", "question", "isOther", "options")
	if err != nil {
		return taskinteraction.InteractionQuestion{}, err
	}
	id, err := streamfield.RequiredString(fields, "id", cxcontract.MaxInteractionQuestionID)
	if err != nil || id == "" {
		return taskinteraction.InteractionQuestion{}, taskinteraction.ErrInteractionRequest
	}
	text, err := streamfield.RequiredString(fields, "question", cxcontract.MaxInteractionQuestionText)
	if err != nil {
		return taskinteraction.InteractionQuestion{}, taskinteraction.ErrInteractionRequest
	}
	isOther := false
	if otherValue, exists := fields["isOther"]; exists {
		isOther, err = streamfield.Bool(otherValue)
		if err != nil {
			return taskinteraction.InteractionQuestion{}, taskinteraction.ErrInteractionRequest
		}
	}
	question := taskinteraction.InteractionQuestion{ID: id, Text: text, FreeText: isOther}
	if optionsValue, exists := fields["options"]; exists {
		question.Options, err = parseOptions(optionsValue)
		if err != nil {
			return taskinteraction.InteractionQuestion{}, err
		}
	}
	question.FreeText = question.FreeText || len(question.Options) == 0
	return question, nil
}

func parseOptions(value providerjson.Value) ([]string, error) {
	var options []string
	err := value.Array(func(value providerjson.Value) error {
		if len(options) >= cxcontract.MaxInteractionOptions {
			return taskinteraction.ErrInteractionRequest
		}
		fields, err := value.Object("label")
		if err != nil {
			return err
		}
		label, err := streamfield.RequiredString(fields, "label", cxcontract.MaxInteractionOptionLabel)
		if err != nil || label == "" {
			return taskinteraction.ErrInteractionRequest
		}
		options = append(options, label)
		return nil
	})
	return options, err
}
