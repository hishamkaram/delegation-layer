package hostmemory

import (
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/reserve"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/verdict"
)

func Classify(r measurement.Reading[measurement.HostMemory]) verdict.Outcome {
	if r.Skipped() {
		return verdict.Skipped()
	}
	if !r.OK {
		return verdict.Unknown(r.Failure())
	}
	switch r.Value.Source {
	case measurement.MemorySourceVMPressure:
		return VM(r.Value.VM)
	case measurement.MemorySourceAvailable:
		return Available(r.Value.Total, r.Value.Available)
	}
	return verdict.Unknown(resourceadmission.ReasonMalformed)
}

// Available judges Linux available memory against the host reserve:
// below half the reserve is critical, below the reserve is hot.
func Available(total, available uint64) verdict.Outcome {
	if total == 0 || available > total {
		return verdict.Unknown(resourceadmission.ReasonMalformed)
	}
	threshold := reserve.Bytes(total)
	switch {
	case available < threshold/2:
		return verdict.Critical()
	case available < threshold:
		return verdict.Hot()
	default:
		return verdict.Clear()
	}
}

// VM judges the native macOS flag. Available memory is not a
// macOS refusal rule.
func VM(level measurement.VMPressure) verdict.Outcome {
	switch level {
	case measurement.VMPressureNormal:
		return verdict.Clear()
	case measurement.VMPressureWarning:
		return verdict.Hot()
	case measurement.VMPressureCritical:
		return verdict.Critical()
	}
	return verdict.Unknown(resourceadmission.ReasonMalformed)
}
