package alerts_test

import (
	"os"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/alerts/setting"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/alerts"
	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"
)

func TestMain(m *testing.M) { os.Exit(goroutinecheck.Run(m)) }

func TestGoroutineLeakGuard(t *testing.T) { goroutinecheck.VerifyInstalled(t) }

func TestSetChangesOnlyWhatIsNamed(t *testing.T) {
	saved := setting.Setting{Command: &setting.Command{Executable: "/old", Timeout: 3 * time.Second}}
	command := func(path string, timeout time.Duration) *setting.Command {
		return &setting.Command{Executable: path, Timeout: timeout}
	}
	for name, tc := range map[string]struct {
		flags []string
		want  setting.Setting
	}{
		"desktop on":       {[]string{"--desktop", "on"}, setting.Setting{Desktop: true, Command: saved.Command}},
		"desktop off":      {[]string{"--desktop=off"}, saved},
		"new command":      {[]string{"--command", "/new"}, setting.Setting{Command: command("/new", setting.DefaultTimeout)}},
		"command and time": {[]string{"--command", "/new", "--timeout", "5s"}, setting.Setting{Command: command("/new", 5*time.Second)}},
		"only time":        {[]string{"--timeout", "1m"}, setting.Setting{Command: command("/old", time.Minute)}},
		"clear command":    {[]string{"--clear-command", "--desktop", "on"}, setting.Setting{Desktop: true}},
	} {
		t.Run(name, func(t *testing.T) {
			parsed, err := commandparser.ParseArguments(append([]string{"alerts", "set"}, tc.flags...))
			if err != nil {
				t.Fatal(err)
			}
			got, err := alerts.Change(parsed.Values, saved)
			if err != nil || got.Desktop != tc.want.Desktop || (got.Command == nil) != (tc.want.Command == nil) || got.Command != nil && *got.Command != *tc.want.Command {
				t.Fatalf("change = %+v, %v; want %+v", got, err, tc.want)
			}
			if *saved.Command != *command("/old", 3*time.Second) {
				t.Fatal("the saved choice was changed in place")
			}
		})
	}
	parsed, err := commandparser.ParseArguments([]string{"alerts", "set", "--timeout", "5s"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = alerts.Change(parsed.Values, setting.Default()); err == nil {
		t.Fatal("a time limit was accepted without a command")
	}
}

func TestInvalidRequestsAreRefused(t *testing.T) {
	for name, argv := range map[string][]string{
		"no action":         {"alerts"},
		"unknown action":    {"alerts", "test"},
		"nothing to change": {"alerts", "set"},
		"desktop word":      {"alerts", "set", "--desktop", "yes"},
		"relative command":  {"alerts", "set", "--command", "notify"},
		"long timeout":      {"alerts", "set", "--command", "/notify", "--timeout", "61s"},
		"empty command":     {"alerts", "set", "--desktop", "on", "--command", ""},
		"empty desktop":     {"alerts", "set", "--timeout", "1s", "--desktop", ""},
		"zero timeout":      {"alerts", "set", "--command", "/notify", "--timeout", "0s"},
		"zero and clear":    {"alerts", "set", "--clear-command", "--timeout", "0s"},
		"negative timeout":  {"alerts", "set", "--command", "/notify", "--timeout", "-1s"},
		"set and clear":     {"alerts", "set", "--command", "/notify", "--clear-command"},
		"timeout and clear": {"alerts", "set", "--timeout", "1s", "--clear-command"},
		"positional":        {"alerts", "set", "--desktop", "on", "extra"},
		"show with a flag":  {"alerts", "show", "--desktop", "on"},
		"runner":            {"alerts", "show", "--runner", "/bin/true"},
		"device":            {"alerts", "show", "--device", "laptop"},
	} {
		if _, err := commandparser.ParseArguments(argv); err == nil {
			t.Errorf("%s: %v was accepted", name, argv)
		}
	}
}
