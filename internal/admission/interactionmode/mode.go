// Package interactionmode settles whether a new task is interactive. A caller
// may omit the choice; that omission exists only until the task is created and
// is never saved.
package interactionmode

// Mode names a settled interaction mode in responses. The zero value means the
// mode was not settled.
type Mode string

const (
	Interactive Mode = "interactive"
	Ordinary    Mode = "ordinary"
)

// Of names the settled choice.
func Of(interactive bool) Mode {
	if interactive {
		return Interactive
	}
	return Ordinary
}

// Settle returns the caller's choice, or fallback when the caller made none.
func Settle(interactive, omitted, fallback bool) bool {
	if omitted {
		return fallback
	}
	return interactive
}

// NewTask is what decides the mode of a task that is not saved yet.
type NewTask struct {
	Interactive, Omitted bool // the caller's choice, and whether it was left out
	NoDefault            bool // the request's channel cannot say that no mode was chosen
	Auto                 bool // the provider is not picked yet
	ProviderDefault      bool // the named provider's own default
}

// Settle decides the mode. settled is false while automatic selection still has
// to pick the provider whose default applies. fromDefault reports that only a
// provider's default made the task interactive.
func (n NewTask) Settle() (interactive, fromDefault, settled bool) {
	switch {
	case !n.Omitted:
		return n.Interactive, false, true
	case n.NoDefault:
		return false, false, true
	case n.Auto:
		return false, false, false
	default:
		return n.ProviderDefault, n.ProviderDefault, true
	}
}

// Accepts reports whether a retry may reuse a task saved with the given mode.
// An omitted choice accepts either mode; an explicit one must match.
func Accepts(interactive, omitted, saved bool) bool {
	return omitted || interactive == saved
}
