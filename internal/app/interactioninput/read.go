package interactioninput

import (
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/briefinput"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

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
		if a.Answers != "" || len(a.AnswersBytes) > controlrecord.MaxControlRecordSize {
			return message, controlrecord.ErrControlRecordTooBig
		}
		return message, controlrecord.DecodeStrict(a.AnswersBytes, &message.Answers)
	}
	file, err := os.Open(a.Answers)
	if err != nil {
		return message, err
	}
	data, readErr := boundedio.ReadBounded(file, controlrecord.MaxControlRecordSize)
	if err = errors.Join(readErr, file.Close()); err != nil {
		return message, err
	}
	err = controlrecord.DecodeStrict(data, &message.Answers)
	return message, err
}
