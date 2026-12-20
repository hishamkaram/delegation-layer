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

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	if a.Command == "dispatch" || a.Command == "continue" || a.Command == "preflight" {
		fs.BoolVar(&a.Config.Interactive, "interactive", false, "enable native clarification and supported steering")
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
