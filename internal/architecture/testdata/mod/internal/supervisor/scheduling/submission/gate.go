// Package submission is the fixture's gate owner.
package submission

import (
	"context"

	"example.test/fixture/internal/pueue"
)

// SubmissionGate acknowledges authority once per accepted gate.
func SubmissionGate(stateRoot string) func(context.Context) error {
	return func(context.Context) error {
		return pueue.AcknowledgePrivateSubmissionAuthority(stateRoot)
	}
}
