package transport

import (
	"strings"

	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
)

// recordFaultPrefix is sealed with a task and read back later, possibly by a
// newer Delegate, so this text must not change.
const recordFaultPrefix = "delegate could not use its interaction record: "

// RecordFaultError marks a failure of Delegate's own interaction record as the
// reason that ended a conversation. The provider did not cause it.
type RecordFaultError struct{ Cause error }

func (e *RecordFaultError) Error() string { return recordFaultPrefix + e.Cause.Error() }
func (e *RecordFaultError) Unwrap() error { return e.Cause }

// RecordFaultDiagnostic explains a sealed InteractionFault whose first cause is
// a RecordFaultError. Every other sealed error, including each one that was written
// before RecordFaultError existed, keeps the diagnostic of its provider.
func RecordFaultDiagnostic(sealed string) (outputdiagnostic.OutputDiagnostic, bool) {
	if !strings.HasPrefix(sealed, interactionFaultPrefix+recordFaultPrefix) {
		return outputdiagnostic.OutputDiagnostic{}, false
	}
	return outputdiagnostic.OutputDiagnostic{
		Code: "interaction_record_failed",
		Message: "Delegate could not read or save its own record of this conversation, so it stopped the task and rejected the result. " +
			"This is a fault or a limit of that record, not a failure of the provider. Read what the provider wrote with delegate logs, then continue this task or start a new one.",
	}, true
}
