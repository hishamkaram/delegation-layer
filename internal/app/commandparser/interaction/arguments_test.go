package interaction_test

import (
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"
)

func TestInterspersedReadArguments(t *testing.T) {
	id := strings.Repeat("a", 32)
	for _, argv := range [][]string{
		{"--root", "/state path", "collect", id, "--watch", "2s", "--json"},
		{"collect", "--json", id, "--root=/state path", "--watch=2s"},
		{"collect", "--json", "--watch=2s", "--root=/state path", "--", id},
	} {
		a, err := commandparser.ParseArguments(argv)
		if err != nil {
			t.Fatal(err)
		}
		if a.TaskID != id || a.Root != "/state path" || a.Watch != 2*time.Second || !a.JSON {
			t.Fatalf("literal arguments changed: %+v", a)
		}
	}
}

func TestAReplyMayNameTheQuestionItAnswers(t *testing.T) {
	id := strings.Repeat("a", 32)
	reply := func(task string, extra ...string) []string {
		return append([]string{"reply", task, "--id", id, "--request", "q", "--decline"}, extra...)
	}
	a, err := commandparser.ParseArguments(reply(id, "--question-sequence", "4"))
	if err != nil || a.QuestionSequence != 4 {
		t.Fatalf("%d, %v", a.QuestionSequence, err)
	}
	for name, argv := range map[string][]string{
		"zero":           reply(id, "--question-sequence", "0"),
		"not a number":   reply(id, "--question-sequence", "last"),
		"another device": reply("remote:"+id, "--question-sequence", "4"),
		"guidance":       {"steer", id, "--id", id, "--brief", "brief.md", "--question-sequence", "4"},
	} {
		if _, err = commandparser.ParseArguments(argv); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err = commandparser.ParseArguments(reply("remote:" + id)); err != nil {
		t.Errorf("a remote reply without it: %v", err)
	}
}
