package ownerretry

import (
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
)

// Repeat recognizes the public instruction to repeat ensure-owner before
// an operation is reported. Callers retain the request and any known identity.
func Repeat(root string, response controlresponse.Envelope, code int, err error) bool {
	return err == nil && code == 3 && root != "" && response.RootID == root &&
		response.Command == "supervisor" && response.SchemaVersion == commandoutput.SchemaVersion &&
		response.Status == "" && response.Error == "" && !response.ErrorTruncated &&
		response.ControlFact == nil && response.Failure == nil &&
		preflightPending(response.SupervisorControl)
}

func preflightPending(control *controlresponse.SupervisorControl) bool {
	return control != nil && control.Action == "ensure-owner" && control.State == "blocked" &&
		control.NextAction == "repeat_supervisor_ensure_owner" && control.ReasonCode == "" &&
		control.Upgrade == nil && control.RuntimeRestart == nil && control.MigrationPhase == "" &&
		control.DiagnosticSnapshotAt == "" && control.FirstBlocker == nil && len(control.ClientFailures) == 0
}
