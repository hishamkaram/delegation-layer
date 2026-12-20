package transferfault

import (
	"errors"
)

var ErrConflict = errors.New("remote file identity conflict")

// Marker identifies I/O faults independently from validation failures.
type Marker func(error) error

func (mark Marker) Apply(err error) error {
	if err != nil && mark != nil {
		return mark(err)
	}
	return err
}

// Source validity is distinct from an interrupted filesystem operation. The
// receipt exposes stable reason codes, never unrestricted filesystem errors.
type SourceValidityError struct {
	reason string
	err    error
}

func (e *SourceValidityError) Error() string { return e.err.Error() }
func (e *SourceValidityError) Unwrap() error { return e.err }
func InvalidSource(reason string, err error) error {
	return &SourceValidityError{reason: reason, err: err}
}

// Destination validation can reuse source readers, but its failures describe
// capture I/O and must not reject the user's selected source.
func CaptureIO(err error) error {
	if err == nil {
		return nil
	}
	return &CaptureIOError{err}
}

type CaptureIOError struct{ err error }

func (e *CaptureIOError) Error() string { return e.err.Error() }
func (e *CaptureIOError) Unwrap() error { return e.err }

func (e *SourceValidityError) Reason() string { return e.reason }
