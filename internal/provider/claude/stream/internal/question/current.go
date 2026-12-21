package question

import (
	"errors"
	"strconv"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

func Decode(value providerjson.Value) ([]taskinteraction.InteractionQuestion, error) {
	var questions []taskinteraction.InteractionQuestion
	err := value.Array(func(questionValue providerjson.Value) error {
		question, err := decodeClaudeCurrentQuestion(questionValue, strconv.Itoa(len(questions)+1))
		if err != nil {
			return err
		}
		questions = append(questions, question)
		return nil
	})
	return questions, err
}

func decodeClaudeCurrentQuestion(value providerjson.Value, id string) (taskinteraction.InteractionQuestion, error) {
	fields, err := value.Object("question", "multiSelect", "options")
	if err != nil {
		return taskinteraction.InteractionQuestion{}, err
	}
	text, err := streamfield.RequiredText(fields, "question", clcontract.MaxInteractionTextBytes)
	if err != nil {
		return taskinteraction.InteractionQuestion{}, err
	}
	multiple, err := decodeClaudeCurrentMultiSelect(fields)
	if err != nil {
		return taskinteraction.InteractionQuestion{}, err
	}
	question := taskinteraction.InteractionQuestion{ID: id, Text: text, Multiple: multiple, FreeText: true}
	if options, present := fields["options"]; present {
		question.Options, err = decodeClaudeCurrentOptions(options)
		if err != nil {
			return taskinteraction.InteractionQuestion{}, err
		}
	}
	return question, nil
}

func decodeClaudeCurrentMultiSelect(fields map[string]providerjson.Value) (bool, error) {
	raw, present := fields["multiSelect"]
	if !present {
		return false, nil
	}
	multiple, err := streamfield.RequiredBool(fields, "multiSelect")
	if err != nil {
		return false, err
	}
	if providerjson.IsBoundedNull(raw) {
		return false, errors.New("question multiSelect is not a boolean")
	}
	return multiple, nil
}

func decodeClaudeCurrentOptions(value providerjson.Value) ([]string, error) {
	var options []string
	if err := value.Array(func(optionValue providerjson.Value) error {
		optionFields, err := optionValue.Object("label")
		if err != nil {
			return err
		}
		label, err := streamfield.RequiredText(optionFields, "label", clcontract.MaxInteractionTextBytes)
		if err != nil {
			return err
		}
		options = append(options, label)
		return nil
	}); err != nil {
		return nil, err
	}
	return options, nil
}
