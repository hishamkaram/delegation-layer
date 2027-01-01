// Package supervisorguidance explains the owner's public decision without
// inferring permission to retry from a later diagnostic observation.
package supervisorguidance

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/startreview"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootrefusal"
)

// ClientFact formats one path-free observation for both upgrade commands.
func ClientFact(failure supervisorfailure.ClientFailure) string {
	return fmt.Sprintf("supervisor client phase=%s step=%s cause=%s outcome_unknown=%t", failure.Phase, failure.Step, failure.Cause, failure.OutcomeUnknown)
}

func Explain(c response.SupervisorControl) string {
	if c.Upgrade != nil && c.Upgrade.Abandoned {
		return "Preparation released. Check current readiness with delegate supervisor status."
	}
	switch c.NextAction {
	case "inspect_installation_upgrade":
		return "An installation change is pending. Run delegate upgrade --status. Keep the operation ID and follow its next action."
	case "repeat_abandon_upgrade":
		return "Cleanup is unfinished. Repeat the same --abandon-upgrade request with the original operation ID."
	case "repeat_supervisor_ensure_owner":
		return "The supervisor is still preparing. Repeat the same ensure-owner request with the same root and options."
	case "install_then_complete_upgrade":
		return "Preparation finished. Install the intended release and use the completion command for this operation."
	case "run_supervisor_migrate":
		return "An earlier supervisor migration needs attention. Use delegate supervisor migrate with the same root."
	case "wait_for_legacy_work":
		return "Existing work is blocking migration. Wait for it to finish, then check delegate supervisor status with the same root."
	case "stop_and_report":
		return stopped(c)
	}
	return ""
}

func stopped(c response.SupervisorControl) string {
	if rootrefusal.IsReason(c.ReasonCode) || entryrefusal.IsReason(c.ReasonCode) {
		// The error already says how to correct the state root.
		return ""
	}
	if startreview.StartRequiresReview(c.ReasonCode) {
		return "Delegate cannot confirm the last supervisor start. Keep its records. Do not start another daemon. Share the operation ID and reason with support."
	}
	if c.ReasonCode == "upgrade_operation_mismatch" {
		return "This request does not match an eligible preparation. Check delegate supervisor status with the same root before choosing an operation."
	}
	for _, failure := range c.ClientFailures {
		if failure.OutcomeUnknown {
			return "Supervisor request outcome unknown. Do not repeat it. Keep the records and inspect delegate supervisor status --json for the same root."
		}
	}
	if reason := Reason(c.ReasonCode); reason != "" {
		return reason + " Keep the records and inspect delegate supervisor status --json for the same root."
	}
	if c.Action == "migrate" || c.Action == "ensure-owner" || c.Upgrade != nil {
		return "Delegate could not verify a safe transition. Keep the records. Run delegate supervisor status --json with the same root and share the operation ID and reason with support."
	}
	return ""
}

// Reason explains only a verified owner code. NextAction remains authoritative.
func Reason(code string) string {
	switch code {
	case "upgrade_context_invalid":
		return "The supervisor rejected the upgrade context."
	case "upgrade_preflight_failed":
		return "The supervisor could not verify upgrade prerequisites."
	case "initial_preparation_failed":
		return "The supervisor could not confirm initial preparation."
	case "owner_upgrade_unsupported":
		return "The running supervisor does not support this upgrade action."
	case "upgrade_host_outcome_invalid":
		return "The supervisor returned an invalid upgrade result."
	case "observation_canceled":
		return "The supervisor maintenance check was canceled."
	case "evidence_unreadable":
		return "The supervisor could not read the saved evidence."
	case "owner_busy":
		return "The supervisor is handling another request."
	case "owner_reconciliation_pending":
		return "The supervisor has not finished reconciling its records."
	default:
		return ""
	}
}
