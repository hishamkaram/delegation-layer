package message

import (
	"errors"
	"flag"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/content"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/dismissal"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

var errOneReply = errors.New("reply takes exactly one of --answers FILE, --decline or --cancel")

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
		return validateReply(a)
	}
	return content.ValidateSources(a.Brief, a.BriefBytes, true)
}

func validateReply(a commandinput.Values) error {
	if a.RequestID == "" {
		return errors.New("reply requires --request ID, --id MESSAGE_ID and one of --answers FILE, --decline or --cancel")
	}
	if a.QuestionSequence != 0 && strings.HasPrefix(a.TaskID, "remote:") {
		return errors.New("--question-sequence requires a local task ID")
	}
	if a.Dismissal == "" {
		return content.ValidateSources(a.Answers, a.AnswersBytes, true)
	}
	if a.Answers != "" || a.AnswersBytes != nil {
		return errOneReply
	}
	return nil
}

// dismiss registers one way to end a question without an answer.
func dismiss(fs *flag.FlagSet, a *commandinput.Values, action, usage string) {
	fs.BoolFunc(action, usage, func(value string) error {
		chosen, err := strconv.ParseBool(value)
		if err != nil || !chosen {
			return err
		}
		if a.Dismissal != "" && a.Dismissal != action {
			return errOneReply
		}
		a.Dismissal = action
		return nil
	})
}

func Register(fs *flag.FlagSet, a *commandinput.Values) bool {
	if a.Command == "reply" || a.Command == "steer" {
		fs.StringVar(&a.MessageID, "id", "", "idempotent message ID")
		fs.StringVar(&a.Author, "author", "", "label naming who wrote the message; not proof of identity (default: cli)")
		if a.Command == "reply" {
			fs.StringVar(&a.RequestID, "request", "", "pending request ID")
			fs.Func("question-sequence", "refuse the reply unless this event sequence asked the open question; local tasks only", func(value string) error {
				sequence, err := strconv.ParseUint(value, 10, 64)
				if err != nil || sequence == 0 {
					return errors.New("must be the sequence of a request event")
				}
				a.QuestionSequence = sequence
				return nil
			})
			fs.StringVar(&a.Answers, "answers", "", "answers JSON file")
			dismiss(fs, a, dismissal.Decline, "refuse to answer, when the request is dismissible; the provider may end its turn")
			dismiss(fs, a, dismissal.Cancel, "close the request without a decision, when it is dismissible; the provider may end its turn")
		} else {
			fs.StringVar(&a.Brief, "brief", "", "steering brief file")
		}
		return true
	}
	return false
}
