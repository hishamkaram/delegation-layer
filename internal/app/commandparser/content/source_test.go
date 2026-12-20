package content_test

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/admission/dispatch"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/interaction/message"
)

func TestProgrammaticContentSourcesAreExclusive(t *testing.T) {
	for _, command := range []string{"dispatch", "steer", "reply"} {
		args := commandinput.Values{Command: command, Provider: "codex:exec", Cwd: "/work", BriefBytes: []byte("prompt"), MessageOptions: commandinput.MessageOptions{MessageID: strings.Repeat("a", 32), RequestID: strings.Repeat("b", 32)}}
		if command == "reply" {
			args.AnswersBytes = []byte(`{"answers":[]}`)
		}
		var err error
		if command == "dispatch" {
			args.Config.Permission, args.Config.Budget = "read-only", "1m"
			err = dispatch.Validate(&args, nil)
		} else {
			err = message.Validate(args)
		}
		if err != nil {
			t.Errorf("%s inline content refused: %v", command, err)
		}
		args.Brief = "/path"
		if command == "reply" {
			args.Answers = "/path"
		}
		if command == "dispatch" {
			err = dispatch.Validate(&args, nil)
		} else {
			err = message.Validate(args)
		}
		if err == nil {
			t.Errorf("%s accepted conflicting content sources", command)
		}
	}
}
