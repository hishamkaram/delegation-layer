package interactioninput

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/controlinput"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/briefinput"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

// Read builds the message a caller asked to send. Without a chosen label its
// author is the surface it came through.
func Read(a commandinput.Values, surface string) (taskinteraction.InteractionMessage, error) {
	message := taskinteraction.InteractionMessage{ID: a.MessageID, Kind: a.Command, RequestID: a.RequestID, Author: a.Author}
	if message.Author == "" {
		message.Author = surface
	}
	if a.Command == "steer" {
		data, err := briefinput.ReadBriefInput(a.Brief, a.BriefBytes)
		message.Text = string(data)
		return message, err
	}
	if a.Dismissal != "" {
		message.Action = a.Dismissal
		return message, nil
	}
	if a.AnswersBytes != nil {
		if a.Answers != "" {
			return message, errTwoAnswers
		}
		return message, controlinput.Decode(a.AnswersBytes, &message.Answers)
	}
	return message, controlinput.ReadAnswers(a.Answers, &message.Answers)
}

var errTwoAnswers = errors.New("the answers came both as a file and as text; pass one of them")
