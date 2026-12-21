package guisession

import (
	"errors"

	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
)

var ( // ErrUnavailable means no helper ran owner work for this request, so the
	// caller can establish in its own session. It never means GUI is absent.
	ErrUnavailable = errors.New("macOS GUI login session establishment unavailable")
	// ErrUnresolved means a helper may have run owner work. The caller must not
	// start a second birth path; a later attempt joins the same election.
	ErrUnresolved = errors.New("macOS GUI login session establishment did not complete")
)

// EstablishmentFailedError is a helper's establishment failure. It remains
// unresolved, since the helper's attempt may have started an owner, and
// carries the helper's classified reason for the caller's public failure.
type EstablishmentFailedError struct {
	Reason infrapreparation.PreparationReason
}

func (e *EstablishmentFailedError) Error() string {
	if e.Reason == "" {
		return "GUI session helper establishment failed"
	}
	return "GUI session helper establishment failed: " + string(e.Reason)
}

func (e *EstablishmentFailedError) Unwrap() error { return ErrUnresolved }
