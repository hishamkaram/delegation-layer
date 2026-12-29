package contributorprovider

import (
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/provider/answers"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/testutil/contributorprovider/protocol"
)

// turn is one validated envelope of either protocol.
type turn struct {
	taskID, sessionID, status string
	several                   bool
	answers                   []answers.Answer
}

// decodeTurn accepts the several-answers protocol only for a revision that
// defines it; an older revision sees that envelope as malformed.
func decodeTurn(data []byte, several bool) (turn, error) {
	// encoding/json replaces invalid UTF-8 inside strings. Validate original
	// evidence first so malformed provider bytes cannot become a valid answer.
	if !utf8.Valid(data) {
		return turn{}, errors.New("invalid contributor-proof UTF-8 envelope")
	}
	var single Envelope
	singleErr := controlrecord.DecodeStrict(data, &single)
	if singleErr == nil {
		return singleTurn(single)
	}
	if !several {
		return turn{}, singleErr
	}
	var envelope protocol.SeveralEnvelope
	if err := controlrecord.DecodeStrict(data, &envelope); err != nil {
		return turn{}, errors.Join(singleErr, err)
	}
	return severalTurn(envelope)
}

func singleTurn(envelope Envelope) (turn, error) {
	if envelope.Protocol != Protocol {
		return turn{}, errors.New("invalid contributor-proof protocol envelope")
	}
	if envelope.Status != "complete" && envelope.Status != "rejected" {
		return turn{}, fmt.Errorf("invalid contributor-proof status %q", envelope.Status)
	}
	return identifiedTurn(turn{
		taskID: envelope.TaskID, sessionID: envelope.SessionID, status: envelope.Status,
		answers: []answers.Answer{{Origin: answers.Caller, Text: envelope.Answer}},
	})
}

func severalTurn(envelope protocol.SeveralEnvelope) (turn, error) {
	if envelope.Protocol != protocol.SeveralProtocol || envelope.Status != "complete" || len(envelope.Answers) == 0 {
		return turn{}, errors.New("invalid contributor-proof several-answers envelope")
	}
	list := make([]answers.Answer, 0, len(envelope.Answers))
	for _, answer := range envelope.Answers {
		origin := answers.Origin(answer.Origin)
		if !origin.Known() {
			return turn{}, fmt.Errorf("invalid contributor-proof answer origin %q", answer.Origin)
		}
		list = append(list, answers.Answer{Origin: origin, Text: answer.Text})
	}
	return identifiedTurn(turn{taskID: envelope.TaskID, sessionID: envelope.SessionID, status: envelope.Status, several: true, answers: list})
}

func identifiedTurn(observed turn) (turn, error) {
	if err := recordid.ValidateTaskID(observed.taskID); err != nil {
		return turn{}, err
	}
	if !validSessionID(observed.sessionID) {
		return turn{}, errors.New("invalid contributor-proof session ID")
	}
	return observed, nil
}
