//go:build linux || darwin

package lifetime_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/schedulerfixture"
)

func TestNativeSchedulerHostSignals(t *testing.T) {
	schedulerfixture.Exercise(t, lifetime.SignalHostFixture)
}
