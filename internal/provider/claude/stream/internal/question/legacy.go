package question

import (
	"encoding/json"
	"strconv"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

type claudeQuestionInput struct {
	Questions []struct {
		Question    string `json:"question"`
		MultiSelect bool   `json:"multiSelect"`
		Options     []struct {
			Label string `json:"label"`
		} `json:"options"`
	} `json:"questions"`
}

func DecodeLegacy(input json.RawMessage, toolUseID string) (map[string]json.RawMessage, []taskinteraction.InteractionQuestion, error) {
	var decoded claudeQuestionInput
	if err := json.Unmarshal(input, &decoded); err != nil {
		return nil, nil, err
	}
	var fields map[string]json.RawMessage
	var questions []taskinteraction.InteractionQuestion
	if toolUseID == "" {
		return nil, nil, taskinteraction.ErrInteractionRequest
	}
	if err := json.Unmarshal(input, &fields); err != nil {
		return nil, nil, err
	}
	for index, q := range decoded.Questions {
		question := taskinteraction.InteractionQuestion{ID: strconv.Itoa(index + 1), Text: q.Question, Multiple: q.MultiSelect, FreeText: true}
		for _, option := range q.Options {
			question.Options = append(question.Options, option.Label)
		}
		questions = append(questions, question)
	}
	return fields, questions, nil
}
