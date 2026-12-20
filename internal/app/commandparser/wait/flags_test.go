package wait_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskids"
)

func TestWaitArgumentsValidateEveryIDAndMode(t *testing.T) {
	for _, rest := range [][]string{
		nil,
		{taskids.First + " " + taskids.Second},
		{taskids.First, "malformed"},
		{taskids.First, taskids.First},
		{"--any", "--all", taskids.First},
		{"--watch", "-1s", taskids.First},
	} {
		if _, err := app.ParseArguments(append([]string{"wait"}, rest...)); err == nil {
			t.Errorf("accepted invalid wait argv %q", rest)
		}
	}
	args, err := app.ParseArguments(append([]string{"wait"}, []string{taskids.First, "--json", "--watch", "0s", taskids.Second}...))
	if err != nil || args.WaitAll || args.Watch != 0 || !args.JSON || !reflect.DeepEqual(args.WaitTaskIDs, []string{taskids.First, taskids.Second}) {
		t.Fatalf("argument boundaries changed: %+v, %v", args, err)
	}
	defaults, err := app.ParseArguments(append([]string{"wait"}, []string{taskids.First}...))
	if err != nil || defaults.Watch != 5*time.Minute {
		t.Fatalf("default watch=%v, err=%v", defaults.Watch, err)
	}
}
