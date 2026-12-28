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

// Accepts reports whether a retry may reuse a task saved with the given mode.
// An omitted choice accepts either mode; an explicit one must match.
func Accepts(interactive, omitted, saved bool) bool {
	return omitted || interactive == saved
}
