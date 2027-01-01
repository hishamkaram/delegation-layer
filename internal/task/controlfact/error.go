package controlfact

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// ControlFactError names a failed boundary observation without publishing its
// unrestricted native cause. The original cause remains available to owners.
type ControlFactError struct {
	ResourceKind string
	ResourceID   string
	FactKind     string
	Name         string
	ReasonCode   string
	NextAction   string
	// Message is the complete public text. When empty, the text is built from
	// the other fields.
	Message string
	// OnlyWhole says that the next action asks the caller to correct a value.
	// That is wrong advice when something else failed too, so readers name such
	// a fact only when it explains the whole error.
	OnlyWhole bool
	Cause     error
}

func (e *ControlFactError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("%s %s: %s %q unavailable (%s); next action: %s", e.ResourceKind, e.ResourceID, e.FactKind, e.Name, e.ReasonCode, e.NextAction)
}

func (e *ControlFactError) Unwrap() error { return e.Cause }

// HoldsFor reports whether the fact may be named for the whole error that
// carries it. The classes of its readers do not count as another fault.
func (e *ControlFactError) HoldsFor(whole error) bool {
	return !e.OnlyWhole || prooferr.ExplainsBelowClasses(e, whole)
}
