package oraclefixture

import (
	"errors"

	"example.test/fixture/internal/task"
	"example.test/fixture/internal/testutil/fake"
)

var Prepared = fake.Prepared

// Fixture placement alone must not bypass classification.
func bypass(err error) bool {
	return errors.Is(err, task.ErrEvidenceFault) // want "classify/decide errors.Is decides task.ErrEvidenceFault outside prooferr.DecisionIs"
}
