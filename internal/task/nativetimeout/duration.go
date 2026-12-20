package nativetimeout

import (
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
)

var errNativeTimeoutBounds = errors.New("native timeout must be positive and no greater than the task budget")

// Parse parses a supplied native timeout and requires it to be
// positive. The budget bound is applied separately because the budget may not
// be known yet.
func Parse(value string) (time.Duration, error) {
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, errNativeTimeoutBounds
	}
	return duration, nil
}

// CheckBudget requires a parsed native timeout to fit inside the
// task budget. An unlimited budget encloses every positive timeout.
func CheckBudget(timeout time.Duration, budget policy.ExecutionBudget) error {
	if !budget.Encloses(timeout) {
		return errNativeTimeoutBounds
	}
	return nil
}

// Normalize checks a supplied provider timeout and returns its canonical spelling.
func Normalize(provider, value string, budget policy.ExecutionBudget) (string, error) {
	if value == "" {
		return "", nil
	}
	if err := policy.ValidateProvider(provider); err != nil {
		return "", err
	}
	duration, err := Parse(value)
	if err != nil {
		return "", err
	}
	if err := CheckBudget(duration, budget); err != nil {
		return "", err
	}
	return duration.String(), nil
}
