// Package alerts binds the flags that show and change question alerts.
package alerts

import (
	"errors"
	"flag"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/alerts/setting"
	"github.com/hishamkaram/delegation-layer/internal/app/command"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/callback/limits"
)

func Spec[P any]() command.Spec[P] {
	return command.Spec[P]{Name: "alerts", AllowActionAfterSeparator: true, Summary: "Choose how Delegate tells you that a task asked a question", Children: []command.Spec[P]{
		{
			Name: "show", Summary: "Show the saved choice", Operands: "",
			Example: []string{"delegate", "alerts", "show", "--json"},
		},
		{
			Name: "set", Summary: "Change the saved choice", Operands: "",
			Notes: "\nRequired: at least one of --desktop, --command, --timeout and --clear-command. " +
				"What you do not name stays as it is. The choice covers every provider in this state root. " +
				"A task that has already started keeps the choice it started with. " +
				"The command receives one JSON object on standard input and no arguments. " +
				"It never receives the question's text.\n",
			Example: []string{"delegate", "alerts", "set", "--desktop", "off", "--command", "/path/notify", "--timeout", "10s"},
		},
	}}
}

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	if a.AlertsAction != "set" {
		return
	}
	// Each value is checked here, so an empty one always means "not named".
	fs.Func("desktop", "desktop alert: `on|off`", func(value string) error {
		if value != "on" && value != "off" {
			return errors.New("must be on or off")
		}
		a.AlertDesktop = value
		return nil
	})
	fs.Func("command", "clean absolute `PATH` of your own program, run once per question", func(value string) error {
		a.AlertCommand = value
		return setting.Command{Executable: value, Timeout: setting.DefaultTimeout}.Validate()
	})
	fs.Func("timeout", "time limit `DURATION` of your program, at most 1m (a new program starts with 10s)", func(value string) error {
		timeout, err := time.ParseDuration(value)
		if err == nil && !limits.ValidTimeout(timeout) {
			err = errors.New("must be positive and at most 1m")
		}
		a.AlertTimeout = timeout
		return err
	})
	fs.BoolVar(&a.AlertClearCommand, "clear-command", false, "stop running your program")
}

func Validate(a commandinput.Values, positional []string) error {
	if a.AlertsAction != "show" && a.AlertsAction != "set" {
		return errors.New("alerts requires show or set")
	}
	if err := command.NoPositional("alerts "+a.AlertsAction, positional); err != nil {
		return err
	}
	if a.PueueConfig != "" || a.Runner != "" {
		return errors.New("alerts does not accept --pueue-config or --runner")
	}
	if a.AlertsAction == "show" {
		return nil
	}
	return validateChange(a)
}

func validateChange(a commandinput.Values) error {
	if a.AlertClearCommand && (a.AlertCommand != "" || a.AlertTimeout != 0) {
		return errors.New("alerts set --clear-command cannot be combined with --command or --timeout")
	}
	if a.AlertDesktop == "" && a.AlertCommand == "" && a.AlertTimeout == 0 && !a.AlertClearCommand {
		return errors.New("alerts set requires --desktop, --command, --timeout or --clear-command")
	}
	return nil
}

// Change applies the validated flags to the saved choice.
func Change(a commandinput.Values, saved setting.Setting) (setting.Setting, error) {
	if a.AlertDesktop != "" {
		saved.Desktop = a.AlertDesktop == "on"
	}
	switch {
	case a.AlertClearCommand:
		saved.Command = nil
	case a.AlertCommand != "":
		saved.Command = &setting.Command{Executable: a.AlertCommand, Timeout: timeoutOrDefault(a)}
	case a.AlertTimeout != 0 && saved.Command == nil:
		return saved, errors.New("alerts set --timeout needs a command; add --command PATH")
	case a.AlertTimeout != 0:
		saved.Command = &setting.Command{Executable: saved.Command.Executable, Timeout: a.AlertTimeout}
	}
	return saved, nil
}

func timeoutOrDefault(a commandinput.Values) time.Duration {
	if a.AlertTimeout == 0 {
		return setting.DefaultTimeout
	}
	return a.AlertTimeout
}
