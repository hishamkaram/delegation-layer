package attach_test

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskids"
)

func TestAttachArguments(t *testing.T) {
	parsed, err := app.ParseArguments([]string{"attach", taskids.First, "--native", "--json", "--after", "cursor", "--root", "/state"})
	if err != nil || parsed.TaskID != taskids.First || !parsed.AttachNative || parsed.AttachAll || parsed.AttachAfter != "cursor" || parsed.Root != "/state" {
		t.Fatalf("%+v, %v", parsed.AttachOptions, err)
	}
	if screen, screenErr := app.ParseArguments([]string{"attach", taskids.First, "--all-output"}); screenErr != nil || !screen.OwnsTerminal() || parsed.OwnsTerminal() {
		t.Fatalf("%+v, %v", screen.AttachOptions, screenErr)
	}
	for name, test := range map[string]struct {
		rest []string
		says string
	}{
		"no task":             {[]string{"--json"}, "TASK_ID"},
		"two tasks":           {[]string{taskids.First, taskids.Second, "--json"}, "TASK_ID"},
		"malformed task":      {[]string{"abc", "--json"}, "task ID"},
		"native for a person": {[]string{taskids.First, "--native"}, "only with --json"},
		"input of a person":   {[]string{taskids.First, "--input"}, "only with --json"},
		"cursor for a person": {[]string{taskids.First, "--after", "cursor"}, "only with --json"},
		"two starting points": {[]string{taskids.First, "--json", "--all-output", "--after", "cursor"}, "--all-output"},
		"empty cursor":        {[]string{taskids.First, "--json", "--after="}, "CURSOR"},
		"relative root":       {[]string{taskids.First, "--json", "--root", "state"}, "--root"},
		"remote task":         {[]string{"remote:" + taskids.First, "--json"}, "on the machine that runs the task"},
	} {
		if _, err := app.ParseArguments(append([]string{"attach"}, test.rest...)); err == nil || !strings.Contains(err.Error(), test.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
