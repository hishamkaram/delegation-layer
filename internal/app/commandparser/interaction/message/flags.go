package message

import (
	"errors"
	"flag"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/content"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

func Validate(a commandinput.Values) error {
	if a.Command != "reply" && a.Command != "steer" {
		return nil
	}
	if err := recordid.ValidateTaskID(a.MessageID); err != nil {
		return err
	}
	if err := author.Validate(a.Author); err != nil {
		return err
	}
	if a.Command == "reply" {
		if err := content.ValidateSources(a.Answers, a.AnswersBytes, true); err != nil {
			return err
		}
	}
	if a.Command == "reply" && a.RequestID == "" {
		return errors.New("reply requires --request ID --answers FILE --id MESSAGE_ID")
	}
	if a.Command == "steer" {
		return content.ValidateSources(a.Brief, a.BriefBytes, true)
	}
	return nil
}

func Register(fs *flag.FlagSet, a *commandinput.Values) bool {
	if a.Command == "reply" || a.Command == "steer" {
		fs.StringVar(&a.MessageID, "id", "", "idempotent message ID")
		fs.StringVar(&a.Author, "author", "", "label naming who wrote the message; not proof of identity (default: cli)")
		if a.Command == "reply" {
			fs.StringVar(&a.RequestID, "request", "", "pending request ID")
			fs.StringVar(&a.Answers, "answers", "", "answers JSON file")
		} else {
			fs.StringVar(&a.Brief, "brief", "", "steering brief file")
		}
		return true
	}
	return false
}
