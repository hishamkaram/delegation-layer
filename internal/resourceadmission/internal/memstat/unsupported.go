//go:build !linux && !darwin

package memstat

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
)

// Other platforms build but are not supported: memory is reported
// unavailable instead of guessed.
func Read(context.Context) measurement.Reading[measurement.HostMemory] {
	return measurement.Unobserved[measurement.HostMemory](resourceadmission.ReasonUnsupportedPlatform)
}
