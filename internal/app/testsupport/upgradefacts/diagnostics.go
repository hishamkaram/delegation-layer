package upgradefacts

import (
	"encoding/json"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"

	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
)

func Log(t *testing.T, root string, response controlresponse.Envelope, arguments []string, attempts []Attempt, totalAttempts int) {
	t.Helper()
	phase, found, observeErr := generationhistory.ObservePrivateMigrationPhase(root)
	facts := Failure(response, arguments, phase, found, observeErr)
	facts.Attempts = attempts
	facts.TotalAttempts = totalAttempts
	data, err := json.Marshal(facts)
	if err != nil {
		t.Log("public cold upgrade failure metadata could not be encoded")
		return
	}
	t.Logf("public cold upgrade failure facts: %s", data)
}

type Diagnostic struct {
	Step                string                                  `json:"step"`
	ControlPresent      bool                                    `json:"control_present"`
	State               string                                  `json:"state"`
	MigrationPhase      string                                  `json:"migration_phase"`
	UpgradePhase        string                                  `json:"upgrade_phase"`
	ReasonCode          string                                  `json:"reason_code"`
	NextAction          string                                  `json:"next_action"`
	OperationID         string                                  `json:"operation_id"`
	ControlFact         *controlresponse.ControlFact            `json:"control_fact,omitempty"`
	OwnerMigrationState string                                  `json:"owner_migration_state"`
	OwnerMigrationPhase generationhistory.PrivateMigrationPhase `json:"owner_migration_phase,omitempty"`
	Attempts            []Attempt                               `json:"attempts,omitempty"`
	TotalAttempts       int                                     `json:"total_attempts"`
}

type Attempt struct {
	Attempt                int                                     `json:"attempt"`
	ExitCode               int                                     `json:"exit_code"`
	CommandError           bool                                    `json:"command_error"`
	ResponseError          bool                                    `json:"response_error"`
	ResponseErrorTruncated bool                                    `json:"response_error_truncated"`
	RootMatches            bool                                    `json:"root_matches"`
	ControlPresent         bool                                    `json:"control_present"`
	UpgradePresent         bool                                    `json:"upgrade_present"`
	State                  string                                  `json:"state"`
	MigrationPhase         string                                  `json:"migration_phase"`
	UpgradePhase           string                                  `json:"upgrade_phase"`
	ReasonCode             string                                  `json:"reason_code"`
	NextAction             string                                  `json:"next_action"`
	OperationID            string                                  `json:"operation_id"`
	OwnerMigrationPhase    generationhistory.PrivateMigrationPhase `json:"owner_migration_phase,omitempty"`
	OwnerMigrationFound    bool                                    `json:"owner_migration_found"`
	OwnerObservationError  bool                                    `json:"owner_observation_error"`
}

// Each bounded attempt keeps only public metadata and the migration owner's
// passive validated phase, never raw command/response/observation errors.
func Observe(root, rootID string, response controlresponse.Envelope, attempt, code int, commandErr error) Attempt {
	phase, found, observeErr := generationhistory.ObservePrivateMigrationPhase(root)
	facts := Attempt{
		Attempt: attempt, ExitCode: code, CommandError: commandErr != nil,
		ResponseError: response.Error != "", ResponseErrorTruncated: response.ErrorTruncated,
		RootMatches:         response.RootID == rootID,
		OwnerMigrationPhase: phase, OwnerMigrationFound: found, OwnerObservationError: observeErr != nil,
	}
	if control := response.SupervisorControl; control != nil {
		facts.ControlPresent = true
		facts.State, facts.MigrationPhase = control.State, control.MigrationPhase
		facts.ReasonCode, facts.NextAction = control.ReasonCode, control.NextAction
		if control.Upgrade != nil {
			facts.UpgradePresent = true
			facts.OperationID, facts.UpgradePhase = coldUpgradeDiagnosticOperation(control.Upgrade.OperationID), control.Upgrade.Phase
		}
	}
	return facts
}

// The original response and migration owner supply facts. This test-only copy
// never includes raw errors, argv, restart tokens or a new recovery decision.
func Failure(response controlresponse.Envelope, arguments []string, phase generationhistory.PrivateMigrationPhase, found bool, observeErr error) Diagnostic {
	facts := Diagnostic{Step: "ensure_owner", OwnerMigrationState: "absent"}
	for _, argument := range arguments {
		switch argument {
		case "--prepare-upgrade":
			facts.Step = "prepare_upgrade"
		case "--complete-upgrade":
			facts.Step = "complete_upgrade"
		}
	}
	if observeErr != nil {
		facts.OwnerMigrationState = "unreadable"
	} else if found {
		facts.OwnerMigrationState, facts.OwnerMigrationPhase = "observed", phase
	}
	if response.ControlFact != nil {
		copy := *response.ControlFact
		facts.ControlFact = &copy
	}
	if control := response.SupervisorControl; control != nil {
		facts.ControlPresent = true
		facts.State, facts.MigrationPhase = control.State, control.MigrationPhase
		facts.ReasonCode, facts.NextAction = control.ReasonCode, control.NextAction
		if control.Upgrade != nil {
			facts.OperationID, facts.UpgradePhase = coldUpgradeDiagnosticOperation(control.Upgrade.OperationID), control.Upgrade.Phase
		}
	}
	return facts
}

func coldUpgradeDiagnosticOperation(operation string) string {
	if _, err := infraupgrade.ParseUpgradeOperationID(operation); err != nil {
		return ""
	}
	return operation
}
