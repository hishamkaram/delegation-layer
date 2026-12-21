// Package recurrence adapts gocron's calendar lookup to Delegate's minute,
// timezone and first-realization policy. It owns no timers or persisted state.
package recurrence

import "errors"

var ErrRangeExhausted = errors.New("no occurrence in the supported instant range")
