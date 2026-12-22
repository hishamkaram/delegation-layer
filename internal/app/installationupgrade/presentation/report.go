// Package presentation maps bounded upgrade outcomes to the CLI and JSON.
package presentation

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/rootcontrol"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorguidance"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/selector"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

type result struct {
	installationupgrade.Report
	Message        string                            `json:"message"`
	ClientFailures []supervisorfailure.ClientFailure `json:"supervisor_client_failures,omitempty"`
}

func Write(w io.Writer, machine bool, report installationupgrade.Report, cause error) int {
	message, code := explain(&report, cause)
	clients := supervisorfailure.UpgradeClientFailures(cause)
	for _, failure := range clients {
		if failure.OutcomeUnknown {
			message += " Supervisor request outcome unknown. Do not repeat the request. Keep the operation records."
			break
		}
	}
	if report.RefusalSaveUnconfirmed {
		message += " Delegate could not confirm saving this refusal. Keep this output and stop even if a later status suggests retrying."
	}
	if report.Gateway == "additional_failure" {
		message += " Another check also failed. Keep the operation records."
	}
	if report.Cleanup == "download_cleanup_failed" {
		message += " The temporary download also could not be removed (download_cleanup_failed). Check temporary directory permissions."
	}
	reply := result{Report: report, Message: message, ClientFailures: clients}
	if machine {
		if err := json.NewEncoder(w).Encode(reply); err != nil {
			return 1
		}
		return code
	}
	if _, err := fmt.Fprintln(w, reply.human()); err != nil {
		return 1
	}
	return code
}

func (report result) human() string {
	parts := []string{report.Message}
	for _, failure := range report.ClientFailures {
		parts = append(parts, supervisorguidance.ClientFact(failure))
	}
	if report.Active != "" {
		parts = append(parts, "Active version "+report.Active+".")
	}
	if len(report.Requested) > 0 {
		parts = append(parts, fmt.Sprintf("Stop requested for %d tasks.", len(report.Requested)))
	}
	for _, item := range report.Integrations {
		parts = append(parts, item.Item+" "+item.Status+".", item.Action)
	}
	if report.Operation != "" {
		parts = append(parts, "Operation "+report.Operation+".")
	}
	if report.Reason != "" {
		parts = append(parts, "Reason "+report.Reason+".")
	}
	if report.Detail != "" {
		parts = append(parts, "Detail "+report.Detail+".")
	}
	if report.Next != "" {
		parts = append(parts, report.Next)
	}
	return strings.Join(parts, " ")
}

func identityProblem(r *installationupgrade.Report) (string, int) {
	code := 3
	if r.State != "pending" && (r.Phase == "" || r.Phase == activation.Offered) {
		r.State, code = "blocked", 1
	} else if r.State != "pending" {
		r.State = "incomplete"
	}
	switch r.Reason {
	case "installation_root_changed":
		return "The saved installation root identity no longer matches. Stop and report the mismatch. Keep the root and operation records.", code
	case "installation_root_unverified":
		return "Cannot verify the original installation root. Stop and report the failure. Keep the root and operation records.", code
	case "gateway_source_unverified":
		return "Cannot verify the saved Gateway profile and root. Check delegate gateway status for the original profile.", code
	}
	return "Gateway root identity check failed. Stop and report the mismatch. Keep the original root and profile. Do not re-enroll.", code
}

func status(r *installationupgrade.Report) (string, int) {
	switch r.State {
	case "saved":
		return "Saved task policy " + string(r.Policy) + ". No upgrade started.", 0
	case "current":
		return "The selected release is already installed.", 0
	case "ready":
		return "Delegate is ready.", 0
	case "withdrawn":
		return "The unstarted offer was withdrawn. Tasks and services were left alone.", 0
	case "inactive":
		return "No active update belongs to this login job.", 0
	case "idle":
		return "No installation upgrade is pending. Default task policy is " + string(r.Policy) + ".", 0
	default:
		return "An upgrade is pending at " + string(r.Phase) + ".", 3
	}
}

func explain(r *installationupgrade.Report, err error) (string, int) {
	switch r.Reason {
	case "native_context_changed", "installation_root_changed", "installation_root_unverified", "gateway_source_unverified":
		return identityProblem(r)
	}
	if r.StartRefused() {
		if r.State != "pending" {
			r.State = "incomplete"
		}
		r.Next = "stop_and_report"
		return "Supervisor recovery needs review. Keep the operation and its records. Do not repeat the start or reinstall.", 3
	}
	if err == nil {
		return status(r)
	}
	if r.Reason == "download_cleanup_failed" && (r.State == "ready" || r.State == "current") {
		message, _ := status(r)
		return message + " " + blocker(r, err), 1
	}
	if r.Reason == "login_cleanup_pending" {
		message := "Service restoration finished."
		if errors.Is(err, installationupgrade.ErrRestored) {
			message = restored(r, err)
		}
		return message + " The temporary login job still needs cleanup.", 1
	}
	return interrupted(r, err)
}

func restored(r *installationupgrade.Report, err error) string {
	return describe(r, err) + " Upgrade stopped before activation. Previous service was restored. Canceled tasks stay canceled."
}

func interrupted(r *installationupgrade.Report, err error) (string, int) {
	if errors.Is(err, installationupgrade.ErrRestored) {
		return restored(r, err), 1
	}
	detail := describe(r, err)
	if r.Phase == activation.Offered && prooferr.AllErrorCauses(err, func(cause error) bool { return prooferr.ExactCause(cause, installationupgrade.ErrWaiting) }) {
		return "Upgrade is waiting for your choice. No task was canceled by this request.", 3
	}
	if r.Phase != "" && r.Phase != activation.Offered {
		r.State = "incomplete"
		if r.Next == "" {
			r.Next = "Run delegate upgrade --status to inspect the same operation."
		}
		return detail + " Upgrade is incomplete. Keep this operation and its records.", 3
	}
	r.State = "blocked"
	if detail != "" {
		return detail, 1
	}
	if errors.Is(err, activation.ErrInvalid) {
		return "Cannot verify the saved upgrade. Keep its records and use the Delegate version that started it.", 1
	}
	return blocker(r, err), 1
}

func blocker(r *installationupgrade.Report, err error) string {
	switch {
	case r.Reason == "release_verification_failed":
		return archiveFailure(err)
	case r.Reason == "offer_release_missing":
		return "The staged release is missing. Supply the same verified package or withdraw this unstarted offer."
	case r.Reason == "release_download_failed":
		return "Could not confirm the latest release download. Inspect the release source and download location. No tasks were canceled."
	case r.Reason == "outside_invocation_required":
		return "Run delegate upgrade from a terminal outside the managed task."
	case r.Reason == "unmanaged_installation":
		return "No managed installation was found. Update Delegate using its original installer."
	case r.Reason == "download_cleanup_failed":
		return "The temporary release download could not be removed. Check temporary directory permissions."
	case r.Reason == "service_preflight_failed":
		return "Check scheduler status and gateway upgrade --preview for this profile. Services have not been paused."
	case r.Reason == "login_recovery_unavailable":
		return "Automatic recovery is unavailable. Check login services before updating."
	case errors.Is(err, activation.ErrConflict):
		return "Another installation or operation owns this update. Inspect delegate upgrade --status."
	case errors.Is(err, rootcontrol.ErrBlocked):
		return pendingRootMessage(err)
	case errors.Is(err, rootcontrol.ErrMismatch):
		return "The saved supervisor belongs to another installation. Inspect delegate supervisor status."
	case r.Reason == "root_preflight_failed":
		return "Cannot read this task root. Check the root path and permissions. Keep existing records intact."
	case errors.Is(err, selector.ErrProbe), errors.Is(err, selector.ErrIncomplete):
		return "Cannot verify the selected release layout. Check the release directory and its four required executables."
	case errors.Is(err, selector.ErrConflict):
		return "The destination contains conflicting files. Check the existing Delegate installation."
	default:
		return "Upgrade preflight failed before the operation could be confirmed. Keep the records and inspect delegate upgrade --status."
	}
}

func primary(r *installationupgrade.Report, err error) error {
	if failure, ok := errors.AsType[*installationupgrade.DownloadError](err); ok && prooferr.ExactCause(err, failure) && r.Cleanup == "download_cleanup_failed" {
		// Write reports download cleanup independently of the primary check.
		return failure.Primary
	}
	return err
}

func verificationMessage(role, code string) string {
	switch code {
	case selector.RoleInvalid:
		return "Cannot verify the " + role + " file. Check its presence, ownership and executable permissions."
	case selector.ReplyInvalid:
		return "Invalid version response from " + role + ". Check that all files came from the same trusted release."
	case selector.VersionMismatch:
		return "Version mismatch for " + role + ". Check the release archive and its declared version."
	case selector.ProbeExit:
		return "The " + role + " version command exited unsuccessfully. Check the executable and its dependencies."
	case selector.ProbeTimeout:
		return "The " + role + " version check exceeded its deadline. Check startup delays and system load."
	default:
		return "Cannot confirm the supervised version check for " + role + ". Check delegate-run and system execution restrictions."
	}
}

func pendingRootMessage(err error) string {
	if !prooferr.AllErrorCauses(err, func(cause error) bool { return prooferr.ExactCause(cause, rootcontrol.ErrBlocked) }) {
		return "This root has a pending upgrade. Another check also failed. Keep the records and inspect delegate supervisor status."
	}
	return "This root has a pending upgrade. Inspect delegate supervisor status for its exact operation."
}

func archiveFailure(err error) string {
	if failure, ok := errors.AsType[*installationupgrade.DownloadError](err); ok {
		err = failure.Primary
	}
	switch {
	case errors.Is(err, syscall.ENOSPC):
		return "Not enough disk space for the new release. Free space and retry. No tasks were canceled."
	case errors.Is(err, os.ErrPermission):
		return "Check access to the archive and installation directory. No tasks were canceled."
	default:
		return "Could not verify or unpack the release. Check the package and the release directory. No tasks were canceled."
	}
}
