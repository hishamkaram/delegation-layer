package admission

import (
	"flag"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/admission/continuation"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/admission/dispatch"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser/admission/preflight"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
)

// guardFlag exposes positive default-on CLI flags while keeping zero-value
// Arguments safe for programmatic callers.
type guardFlag struct{ disabled *bool }

func (f guardFlag) String() string {
	if f.disabled == nil {
		return "true"
	}
	return strconv.FormatBool(!*f.disabled)
}
func (f guardFlag) IsBoolFlag() bool { return true }
func (f guardFlag) Set(value string) error {
	enabled, err := strconv.ParseBool(value)
	if err != nil {
		return err
	}
	*f.disabled = !enabled
	return nil
}

// interactionFlag records an explicit interaction choice. Until it is set the
// caller has chosen no mode, so its default is shown as empty.
type interactionFlag struct{ interactive, omitted *bool }

func (f interactionFlag) String() string {
	if f.omitted == nil || *f.omitted {
		return ""
	}
	return strconv.FormatBool(*f.interactive)
}
func (f interactionFlag) IsBoolFlag() bool { return true }
func (f interactionFlag) Set(value string) error {
	interactive, err := strconv.ParseBool(value)
	if err != nil {
		return err
	}
	*f.interactive, *f.omitted = interactive, false
	return nil
}

func interactionUsage(command string) string {
	defaults := map[string]string{
		"dispatch":  "the provider's; ordinary with --device",
		"continue":  "the predecessor's mode",
		"preflight": "the provider's",
	}
	return "enable native clarification and supported steering; --interactive=false for ordinary (default: " + defaults[command] + ")"
}

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	if a.Command == "dispatch" || a.Command == "continue" || a.Command == "preflight" {
		a.InteractionOmitted = true
		fs.Var(interactionFlag{interactive: &a.Config.Interactive, omitted: &a.InteractionOmitted}, "interactive", interactionUsage(a.Command))
	}
	if a.Command == "preflight" {
		preflight.Register(fs, a)
		return
	}
	if a.Command != "dispatch" && a.Command != "continue" {
		return
	}
	fs.StringVar(&a.Config.OutputSilenceTimeout, "output-silence-timeout", "", "optional provider output-silence limit; 0 disables")
	fs.Var(guardFlag{disabled: &a.ResourceGuards.DisableCPU}, "cpu-guard", "check CPU pressure before fresh admission (default true)")
	fs.Var(guardFlag{disabled: &a.ResourceGuards.DisableMemory}, "memory-guard", "check memory pressure before fresh admission (default true)")
	if a.Command == "continue" {
		continuation.Register(fs, a)
		return
	}
	dispatch.Register(fs, a)
}

func Validate(a *commandinput.Values, positional []string) error {
	if _, err := silencepolicy.ParseOutputSilenceTimeout(a.Config.OutputSilenceTimeout); err != nil {
		return err
	}
	switch a.Command {
	case "preflight":
		return preflight.Validate(a, positional)
	case "continue":
		return continuation.Validate(a, positional)
	case "dispatch":
		return dispatch.Validate(a, positional)
	default:
		return nil
	}
}
