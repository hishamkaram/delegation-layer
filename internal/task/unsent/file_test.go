package unsent_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/unsent"
)

var rootID, taskID = strings.Repeat("a", 32), strings.Repeat("b", 32)

func TestWrittenTextComesBackAsItWas(t *testing.T) {
	want := unsent.Written{
		Drafts: []unsent.Draft{
			{Place: unsent.Place{Use: unsent.Guidance}, Text: "use <tabs> & \"quotes\"\nمرحبا 👋\t"},
			{Place: unsent.Place{Use: unsent.Answer, Question: 5, Part: 1}, Picked: []int{0, 2}},
		},
		Letter: &unsent.Letter{Message: taskinteraction.InteractionMessage{Author: "tui", ID: strings.Repeat("c", 32), Kind: "reply", RequestID: "r", TurnID: "t", Answers: map[string][]string{"color": {"blue"}}}, Question: 4},
		Start:  &unsent.Start{TaskID: strings.Repeat("d", 32), Brief: "go on", Budget: "30m"},
	}
	data, err := unsent.Encode(rootID, taskID, want)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := unsent.Decode(rootID, taskID, data); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v, %v", got, err)
	}
	if _, err := unsent.Decode(rootID, rootID, data); !errors.Is(err, recordfault.ErrIdentityMismatch) {
		t.Fatalf("read for another task: %v", err)
	}
}

func TestTextThatCannotBeReadIsNotGuessed(t *testing.T) {
	head := `{"schema_version":1,"root_id":"` + rootID + `","task_id":"` + taskID + `"`
	for name, row := range map[string]struct {
		data string
		want error
	}{
		"cut":             {head, task.ErrEvidenceFault},
		"newer":           {strings.Replace(head, ":1,", ":2,", 1) + `}`, recordfault.ErrUnsupportedSchema},
		"unknown part":    {head + `,"more":1}`, task.ErrEvidenceFault},
		"two records":     {head + `}{}`, task.ErrEvidenceFault},
		"unknown use":     {head + `,"drafts":[{"use":"other","text":"a"}]}`, task.ErrEvidenceFault},
		"one place twice": {head + `,"drafts":[{"use":"brief","text":"a"},{"use":"brief","text":"b"}]}`, task.ErrEvidenceFault},
		"sent and not":    {head + `,"drafts":[{"use":"budget","text":"1h"}],"start":{"task_id":"` + taskID + `","budget":"30m"}}`, task.ErrEvidenceFault},
		"no question":     {head + `,"drafts":[{"use":"answer","text":"a"}]}`, task.ErrEvidenceFault},
	} {
		if _, err := unsent.Decode(rootID, taskID, []byte(row.data)); !errors.Is(err, row.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := unsent.Encode(rootID, taskID, unsent.Written{Drafts: []unsent.Draft{{Place: unsent.Place{Use: unsent.Guidance}, Text: strings.Repeat("x", unsent.MaxSize)}}}); err == nil || !strings.Contains(err.Error(), "takes more than 16 MiB") {
		t.Errorf("too large: %v", err)
	}
}
