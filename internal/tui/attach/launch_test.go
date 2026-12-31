package attach

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/host"
)

func TestWithoutATerminalItNamesTheProgramForm(t *testing.T) {
	var output, diagnostic bytes.Buffer
	a := app.Arguments{Values: commandinput.Values{Command: "attach", TaskID: task}}
	if code := Launch(a, app.Dependencies{}, nil, nil, &output, &diagnostic); code != 2 || output.Len() != 0 || !strings.Contains(diagnostic.String(), "add --json") {
		t.Fatalf("%d %q %q", code, output.String(), diagnostic.String())
	}
}

func TestExitStatus(t *testing.T) {
	for name, test := range map[string]struct {
		ending  host.Ending
		outcome conversation.Outcome
		want    int
	}{
		"left or ended":               {host.Ending{}, conversation.Outcome{}, 0},
		"rejected result":             {host.Ending{}, conversation.Outcome{Exit: 4}, 4},
		"collect required":            {host.Ending{}, conversation.Outcome{Exit: 3}, 3},
		"unresolved save":             {host.Ending{Failed: 1}, conversation.Outcome{Exit: 4}, 1},
		"save still running":          {host.Ending{Forced: true, Pending: 1}, conversation.Outcome{}, 1},
		"signal":                      {host.Ending{Signal: 143, Failed: 1}, conversation.Outcome{}, 143},
		"signal, then a forced leave": {host.Ending{Signal: 143, Forced: true, Pending: 1}, conversation.Outcome{}, 1},
		"fault":                       {host.Ending{Signal: 129, Fault: true}, conversation.Outcome{}, 1},
	} {
		if got := exitCode(test.ending, test.outcome); got != test.want {
			t.Errorf("%s: %d, want %d", name, got, test.want)
		}
	}
}

func TestLeavingSaysHowToGoOn(t *testing.T) {
	for name, test := range map[string]struct {
		outcome  conversation.Outcome
		explicit string
		want     string
	}{
		"running":         {conversation.Outcome{TaskID: "id", Shown: true}, "", "The task goes on without you. To come back: delegate attach id"},
		"running, a root": {conversation.Outcome{TaskID: "id", Shown: true}, "/a b", "The task goes on without you. To come back: delegate attach id --root '/a b'"},
		"resumable":       {conversation.Outcome{TaskID: "id", Shown: true, Ended: true, Resumable: true}, "", "To continue later: delegate --root '/state' continue --task id --budget BUDGET --json"},
		"opening":         {conversation.Outcome{TaskID: "id"}, "", ""},
		"not yet opening": {conversation.Outcome{}, "", ""},
		"new and opening": {conversation.Outcome{TaskID: "new"}, "", "The task goes on without you. To come back: delegate attach new"},
		"over":            {conversation.Outcome{TaskID: "id", Shown: true, Ended: true}, "", ""},
		"to be collected": {conversation.Outcome{TaskID: "id", Shown: true, Collect: true, Failure: "not published"}, "/a b", "delegate: not published\nTo save its result: delegate collect id --root '/a b'"},
		"stopped":         {conversation.Outcome{TaskID: "id", Shown: true, Failure: "unreadable"}, "", "delegate: unreadable\nTo look again: delegate attach id"},
		"unknown":         {conversation.Outcome{TaskID: "id", Failure: "no such task"}, "", "delegate: no such task"},
	} {
		if got := strings.Join(farewell(test.outcome, "id", test.explicit, "/state"), "\n"); got != test.want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestAReplacedRootStartsNothing(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	unchanged := pin(root)
	if err := unchanged(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(root, root+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := unchanged(); err == nil {
		t.Fatal("a missing root is accepted")
	}
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := unchanged(); err == nil {
		t.Fatal("a replaced root is accepted")
	}
}
