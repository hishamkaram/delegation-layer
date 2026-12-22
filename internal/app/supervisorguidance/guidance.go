// Package supervisorguidance explains the owner's public decision without
// inferring permission to retry from a later diagnostic observation.
package supervisorguidance

import (
	"github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/startreview"
)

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
		if startreview.StartRequiresReview(c.ReasonCode) {
			return "Delegate cannot confirm the last supervisor start. Keep its records. Do not start another daemon. Share the operation ID and reason with support."
		}
		if c.ReasonCode == "upgrade_operation_mismatch" {
			return "This request does not match an eligible preparation. Check delegate supervisor status with the same root before choosing an operation."
		}
		if c.Action == "migrate" || c.Action == "ensure-owner" || c.Upgrade != nil {
			return "Delegate could not verify a safe transition. Keep the records. Run delegate supervisor status --json with the same root and share the operation ID and reason with support."
		}
	}
	return ""
}
