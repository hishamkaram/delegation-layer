package presentation

import (
	"errors"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/rootcontrol"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorguidance"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/selector"
)

// describe projects observed causes onto a copy of the report. Never persist
// presentation details or let them replace the owner's recovery decision.
func describe(r *installationupgrade.Report, err error) string {
	err = primary(r, err)
	codes := diagnostic.Codes(err)
	role, check, extra := selector.FailedCheck(err, installationupgrade.ErrRestored, rootcontrol.ErrMismatch)
	detail := selector.Detail(err)
	var parts []string
	if check != "" {
		parts = append(parts, roleMessage(r, role, check, extra, detail))
	}
	for n, code := range codes {
		if code == detail {
			continue
		}
		if n == 0 && check == "" && r.Detail == "" {
			record(r, string(code))
			parts = append(parts, code.Message())
		} else {
			parts = append(parts, string(code)+". "+code.Message())
		}
	}
	if len(parts) == 0 {
		return phaseFailure(r, err)
	}
	switch r.Reason {
	case "release_verification_failed", "release_download_failed":
		if r.Phase == "" {
			parts = append(parts, "No tasks were canceled.")
		}
	case "offer_release_missing":
		parts = append(parts, "The staged offer was missing. Check the original package before deciding whether to withdraw it.")
	}
	return strings.Join(parts, " ")
}

func record(r *installationupgrade.Report, code string) {
	if code == string(diagnostic.RetentionHandoff) && r.State == "restored" && r.Next == "" {
		r.Next = "stop_and_report"
	}
	if r.Reason == "" {
		r.Reason = code
	} else if r.Reason != code && r.Detail == "" {
		r.Detail = code
	}
}

func roleMessage(r *installationupgrade.Report, role, check string, extra bool, detail diagnostic.Code) string {
	if r.Reason == "" || detail == "" {
		record(r, check)
	}
	message := verificationMessage(role, check)
	if detail != "" {
		record(r, string(detail))
		if detail == diagnostic.Partial {
			message = "Previous installation is incomplete. Missing executables include " + role + ". Check the original install directory."
		} else {
			message = role + " verification failed. " + detail.Message()
		}
	}
	if extra {
		if r.Next == "" || r.Next == "check_installation" {
			r.Next = "stop_and_report"
		}
		message += " Another check also failed. Keep the installation records."
	} else if r.Next == "" && (r.Phase == "" || r.Phase == activation.Offered) {
		r.Next = "check_installation"
	}
	return message
}

func phaseFailure(r *installationupgrade.Report, err error) string {
	if r.Phase == "" || r.Phase == activation.Offered {
		if !errors.Is(err, installationupgrade.ErrRestored) {
			return ""
		}
	}
	if reason := supervisorguidance.Reason(r.Detail); reason != "" {
		return reason + " Inspect delegate supervisor status."
	}
	if reason := supervisorguidance.Reason(r.Reason); reason != "" {
		return reason + " Inspect delegate supervisor status."
	}
	switch r.Reason {
	case "task_selection_changed":
		return "The set of tasks changed after approval. Check the current task list."
	case "supervisor_preparation_failed":
		return "Could not prepare the supervisor. Check delegate supervisor status."
	case "supervisor_completion_unconfirmed":
		return "Cannot confirm supervisor handoff. Check delegate supervisor status."
	case "supervisor_readiness_unconfirmed":
		return "Cannot confirm supervisor readiness. Check delegate supervisor status."
	case "service_pause_failed":
		return "Could not confirm the service pause. Inspect scheduler and Gateway status."
	}
	if r.Phase != "" {
		return "Cannot confirm the " + string(r.Phase) + " phase."
	}
	return "Upgrade preparation did not complete."
}
