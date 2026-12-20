package restartrecord

import (
	"fmt"
	"slices"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

const maxRuntimeRestartRetirements = 32

// A retained entry records verified owner closure and exact daemon/endpoint
// absence. It is appended only with the accepted-to-closed retirement commit.
type Retirement struct {
	Successor       restartstate.RuntimeRestartReference `json:"successor"`
	NewPID          int                                  `json:"new_pid"`
	NewProcessStart string                               `json:"new_process_start"`
}

// The existing bootstrap journal owns this record. All mutations require the
// actual root bootstrap EX and the current resident generation commit guard.
// Original owner closure stays with infrastructure; successor acceptance is
// permitted only after its operation-specific start guard verifies that fact.
type Record struct {
	From              restartstate.RuntimeRestartReference `json:"from"`
	Binding           supervisorref.SupervisorRef          `json:"binding"`
	Phase             restartstate.RuntimeRestartPhase     `json:"phase"`
	OldPID            int                                  `json:"old_pid"`
	OldProcessStart   string                               `json:"old_process_start"`
	Successor         restartstate.RuntimeRestartReference `json:"successor,omitempty"`
	NewPID            int                                  `json:"new_pid,omitempty"`
	NewProcessStart   string                               `json:"new_process_start,omitempty"`
	RetiredSuccessors []Retirement                         `json:"retired_successors,omitempty"`
	// HistoricalClosureRequired is immutable and set only when the accepted
	// predecessor daemon's Wait was held by released residents (#215). Readers
	// that predate it reject the unknown field, so they cannot resume the
	// restart without the closure every new reader enforces before daemon_closed.
	HistoricalClosureRequired bool `json:"historical_closure_required,omitempty"`
}

func (record Record) Observation() restartstate.PrivateRuntimeRestartObservation {
	return restartstate.PrivateRuntimeRestartObservation{From: record.From, Binding: record.Binding, Phase: record.Phase, Successor: record.Successor, SuccessorBirthRecorded: record.NewPID != 0 && record.NewProcessStart != ""}
}

func Same(left, right Record) bool {
	return left.From == right.From && left.Binding == right.Binding && left.Phase == right.Phase &&
		left.OldPID == right.OldPID && left.OldProcessStart == right.OldProcessStart &&
		left.Successor == right.Successor && left.NewPID == right.NewPID && left.NewProcessStart == right.NewProcessStart &&
		slices.Equal(left.RetiredSuccessors, right.RetiredSuccessors) && left.HistoricalClosureRequired == right.HistoricalClosureRequired
}

// AcceptanceReplay distinguishes an identical acceptance from a new
// reference that can supersede an already ready predecessor.
func AcceptanceReplay(previous, candidate Record) (bool, error) {
	if previous.From == candidate.From {
		if previous.Binding != candidate.Binding || previous.OldPID != candidate.OldPID || previous.OldProcessStart != candidate.OldProcessStart || previous.HistoricalClosureRequired != candidate.HistoricalClosureRequired {
			return false, protocol.ErrBinding
		}
		return true, nil
	}
	if previous.Phase != restartstate.RuntimeRestartReady {
		return false, restartstate.ErrPrivateRuntimeRestartPending
	}
	return false, nil
}

func validateRuntimeRestartRetirements(record Record) error {
	if len(record.RetiredSuccessors) > maxRuntimeRestartRetirements {
		return protocol.ErrBinding
	}
	old, err := processidentity.NewProcessRef(record.OldPID, record.OldProcessStart)
	if err != nil {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	births := []processidentity.ProcessRef{old}
	if record.NewPID != 0 {
		current, currentErr := processidentity.NewProcessRef(record.NewPID, record.NewProcessStart)
		if currentErr != nil {
			return prooferr.Classify(protocol.ErrBinding, currentErr)
		}
		births = append(births, current)
	}
	references := map[restartstate.RuntimeRestartReference]bool{record.From: true}
	if record.Successor != "" {
		references[record.Successor] = true
	}
	for _, retired := range record.RetiredSuccessors {
		if err = restartstate.ValidateReference(retired.Successor); err != nil || references[retired.Successor] {
			return prooferr.Classify(protocol.ErrBinding, err)
		}
		references[retired.Successor] = true
		birth, birthErr := processidentity.NewProcessRef(retired.NewPID, retired.NewProcessStart)
		if birthErr != nil {
			return prooferr.Classify(protocol.ErrBinding, birthErr)
		}
		for _, previous := range births {
			same, compareErr := processidentity.SameProcess(previous, birth)
			if compareErr != nil || same {
				return prooferr.Classify(protocol.ErrBinding, compareErr)
			}
		}
		births = append(births, birth)
	}
	return nil
}

func Validate(root string, record Record) error {
	if err := restartstate.ValidateReference(record.From); err != nil {
		return err
	}
	if err := generationref.Validate(record.Binding); err != nil || !supervisorroot.IsPrivateConfig(root, record.Binding.ConfigPath) {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	if _, err := processidentity.NewProcessRef(record.OldPID, record.OldProcessStart); err != nil {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	switch record.Phase {
	case restartstate.RuntimeRestartRequested, restartstate.RuntimeRestartShutdownPending, restartstate.RuntimeRestartDaemonClosed:
		if record.Phase != restartstate.RuntimeRestartDaemonClosed && len(record.RetiredSuccessors) != 0 {
			return protocol.ErrBinding
		}
		if record.Successor != "" || record.NewPID != 0 || record.NewProcessStart != "" {
			return protocol.ErrBinding
		}
	case restartstate.RuntimeRestartSuccessorAccepted, restartstate.RuntimeRestartReady:
		if err := restartstate.ValidateReference(record.Successor); err != nil || record.Successor == record.From {
			return prooferr.Classify(protocol.ErrBinding, err)
		}
		if err := validateRuntimeRestartSuccessor(record); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%w: invalid runtime restart phase", protocol.ErrBinding)
	}
	return validateRuntimeRestartRetirements(record)
}

func validateRuntimeRestartSuccessor(record Record) error {
	if record.NewPID == 0 && record.NewProcessStart == "" && record.Phase == restartstate.RuntimeRestartSuccessorAccepted {
		return nil
	}
	newProcess, err := processidentity.NewProcessRef(record.NewPID, record.NewProcessStart)
	if err != nil {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	oldProcess, err := processidentity.NewProcessRef(record.OldPID, record.OldProcessStart)
	if err != nil {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	same, err := processidentity.SameProcess(newProcess, oldProcess)
	if err != nil || same {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	return nil
}

func ValidateRetirementTransition(previous, next Record) error {
	if previous.From != next.From || previous.Binding != next.Binding || previous.OldPID != next.OldPID || previous.OldProcessStart != next.OldProcessStart {
		return protocol.ErrBinding
	}
	if slices.Equal(previous.RetiredSuccessors, next.RetiredSuccessors) {
		if previous.NewPID != 0 && (next.Successor != previous.Successor || next.NewPID != previous.NewPID || next.NewProcessStart != previous.NewProcessStart) {
			return protocol.ErrBinding
		}
		return nil
	}
	expected, err := RetireSuccessor(previous)
	if err != nil || !Same(expected, next) {
		return prooferr.Classify(protocol.ErrBinding, err)
	}
	return nil
}

func RetireSuccessor(record Record) (Record, error) {
	if record.Phase != restartstate.RuntimeRestartSuccessorAccepted || record.NewPID == 0 || record.NewProcessStart == "" {
		return record, restartstate.Pending("successor_birth_unknown", protocol.ErrUnknown)
	}
	if len(record.RetiredSuccessors) >= maxRuntimeRestartRetirements {
		return record, restartstate.RetirementLimit(nil)
	}
	retired := record
	retired.RetiredSuccessors = append(slices.Clone(record.RetiredSuccessors), Retirement{
		Successor: record.Successor, NewPID: record.NewPID, NewProcessStart: record.NewProcessStart,
	})
	retired.Phase, retired.Successor = restartstate.RuntimeRestartDaemonClosed, ""
	retired.NewPID, retired.NewProcessStart = 0, ""
	return retired, nil
}
