package output

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/failure"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/readiness"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	guiobservation "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/observation"
	guiresume "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/resume"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/sourceconflict"
	guitarget "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/target"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootbinding"
)

func Present(response gatewayreply.Response, operationErr error, jsonOutput bool, stdout, stderr io.Writer) int {
	code := 0
	if operationErr != nil {
		response.SourceConflict = sourceconflict.ConflictDetail(operationErr)
	}
	if operationErr != nil {
		response.Failure, response.NextAction, code = failure.Project(operationErr)
		if response.Action == "access" && response.Failure == "migration_acceptance_required" {
			response.NextAction = "run_gateway_access_migrate_with_acceptance"
		}
	}
	if jsonOutput {
		if err := WriteJSON(stdout, response); err != nil {
			return 1
		}
		return code
	}
	if err := WriteHuman(stdout, response); err != nil {
		return 1
	}
	summary := FailureSummary(response)
	if operationErr != nil || summary != "" {
		if _, err := fmt.Fprintf(stderr, "%s; next_action=%s\n", response.Failure, response.NextAction); err != nil {
			return 1
		}
		if summary != "" {
			if _, err := fmt.Fprintln(stderr, summary); err != nil {
				return 1
			}
		}
	}
	return code
}

// Render only bounded known meanings; this does not reclassify child failures.
func FailureSummary(response gatewayreply.Response) string {
	if response.NextAction == "stop_and_report" {
		code := diagnostic.Code(response.Failure)
		if code.IsStateFailure() {
			return code.Message()
		}
	}
	if response.Failure == failure.NotConnected {
		return "This profile has no saved Gateway connection. Run delegate gateway connect to enroll this device, or select a connected profile with --profile."
	}
	if response.NextAction != "inspect_same_profile" {
		return ""
	}
	if response.GUIExitCode != nil && *response.GUIExitCode != 1 {
		return ""
	}
	var reason guiresume.GUIUpgradeResumeReason
	switch response.Failure {
	case "gateway_upgrade_resume_absent":
		reason = guiresume.GUIUpgradeResumeAbsent
	case "gateway_upgrade_resume_incomplete":
		reason = guiresume.GUIUpgradeResumeIncomplete
	case "gateway_upgrade_resume_not_eligible":
		reason = guiresume.GUIUpgradeResumeNotEligible
	case "gateway_upgrade_resume_unsupported":
		reason = guiresume.GUIUpgradeResumeUnsupported
	case "gateway_upgrade_target_unavailable":
		return guitarget.NewTargetError(guitarget.TargetUnavailable, nil).Error()
	case "gateway_upgrade_target_changed":
		return guitarget.NewTargetError(guitarget.TargetChanged, nil).Error()
	case "gateway_native_readiness_required":
		return (&readiness.RequiredError{}).Error()
	default:
		return ""
	}
	return guiresume.NewGUIUpgradeResumeRefusal(reason).Error()
}

func WriteJSON(w io.Writer, response gatewayreply.Response) error {
	data, err := json.Marshal(response)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if len(data) > controlrecord.MaxControlRecordSize {
		return errors.New("gateway_response_too_large")
	}
	count, err := w.Write(data)
	if err == nil && count != len(data) {
		return io.ErrShortWrite
	}
	return err
}

func WriteHuman(stdout io.Writer, response gatewayreply.Response) error {
	if response.SourceConflict != nil {
		if _, err := fmt.Fprintf(stdout, "source_conflict_stage=%s source_conflict_cause=%s\n", response.SourceConflict.Stage, response.SourceConflict.Cause); err != nil {
			return err
		}
	}

	if _, err := fmt.Fprintf(stdout, "gateway %s: profile=%s online=%s execution_readiness=%s\n", response.Action, response.Profile, response.Online, response.ExecutionReadiness); err != nil {
		return err
	}
	if err := writeCredentialHuman(stdout, response.Credential); err != nil {
		return err
	}
	if err := writeAccessHuman(stdout, response); err != nil {
		return err
	}
	if err := writeWorkspacesHuman(stdout, response); err != nil {
		return err
	}
	if response.Service != nil {
		s := response.Service
		if _, err := fmt.Fprintf(stdout, "service=%s installed=%t state=%s stop_requested=%t\n", s.Name, s.Installed, s.State, s.StopRequested); err != nil {
			return err
		}
	}
	if response.Revoked {
		if _, err := io.WriteString(stdout, "device_credential_revoked=true\n"); err != nil {
			return err
		}
	}
	if err := writeUpgradeHuman(stdout, response.Upgrade); err != nil {
		return err
	}
	return writeRootContextHuman(stdout, response.RootContext, response.NextAction)
}

func writeCredentialHuman(stdout io.Writer, credential *deviceclient.ConnectionStatus) error {
	if credential == nil {
		return nil
	}
	if _, err := fmt.Fprintf(stdout, "credential=%s identity_in_use=%t\n", credential.CredentialState, credential.IdentityInUse); err != nil {
		return err
	}
	if credential.IdentityInUse && credential.CredentialState == "unknown" {
		_, err := io.WriteString(stdout, "Credential details were not observed because the identity is in use.\n")
		return err
	}
	return nil
}

func writeWorkspacesHuman(stdout io.Writer, response gatewayreply.Response) error {
	if response.Workspaces != nil {
		for _, workspace := range *response.Workspaces {
			if _, err := fmt.Fprintf(stdout, "workspace=%s id=%s revision=%d enabled=%t directory=%s\n", workspace.Alias, workspace.ID, workspace.Revision, workspace.Enabled, workspace.Directory); err != nil {
				return err
			}
		}
	}
	if response.Workspace != nil {
		w := response.Workspace
		if _, err := fmt.Fprintf(stdout, "workspace=%s id=%s revision=%d enabled=%t directory=%s\n", w.Alias, w.ID, w.Revision, w.Enabled, w.Directory); err != nil {
			return err
		}
	}
	return nil
}

func writeUpgradeHuman(stdout io.Writer, u *gatewayreply.UpgradeObservation) error {
	if u == nil {
		return nil
	}
	_, err := fmt.Fprintf(stdout, "upgrade_phase=%s schema_from=%d schema_to=%d workspaces=%d disabled_workspaces=%d pins=%d execution_policies=%d\nsaved_executable=%s selected_executable=%s native_root=%s root_context_matches=%t capabilities_verified=%t device_identity_preserved=%t service_restarted=%t\n", u.Phase, u.Profile.FromVersion, u.Profile.ToVersion, u.Profile.Workspaces, u.Profile.DisabledWorkspaces, u.Profile.Pins, u.Profile.ExecutionPolicies, u.Native.SavedExecutable, u.Native.SelectedExecutable, u.Native.NativeRoot, u.Native.RootContextMatches, u.Native.CapabilitiesVerified, u.DeviceIdentityPreserved, u.ServiceRestarted)
	if err != nil {
		return err
	}
	if u.InvocationObservation == nil {
		return nil
	}
	o := u.InvocationObservation
	if _, err = fmt.Fprintf(stdout, "invocation_observation=%s observed_at=%s\n", o.State, o.ObservedAt.Format("2006-01-02T15:04:05.999999999Z07:00")); err != nil {
		return err
	}
	if o.Retained == nil {
		return nil
	}
	r := o.Retained
	_, err = fmt.Fprintf(stdout, "retained_selected_executable=%s scope_matches=%t saved_source_matches=%t selected_executable_matches=%t\n", r.SelectedExecutable, r.ScopeMatches, r.SavedSourceMatches, r.SelectedExecutableMatches)
	if err != nil {
		return err
	}
	return writeGUIProgressHuman(stdout, o.Progress)
}

func writeRootContextHuman(stdout io.Writer, r *rootbinding.Reconciliation, next string) error {
	if r == nil {
		return nil
	}
	_, err := fmt.Fprintf(stdout, "root_id=%s origin_device=%d accepted_device=%d inode=%d task_requests=%d inspection_requests=%d already_reconciled=%t\nchallenge=%s next_action=%s\n", r.RootID, r.Origin.Device, r.Accepted.Device, r.Accepted.Inode, r.TaskRequests, r.InspectionRequests, r.AlreadyReconciled, r.Challenge, next)
	return err
}

func writeGUIProgressHuman(stdout io.Writer, progress *guiobservation.GUIUpgradeProgressFacts) error {
	if progress == nil {
		return nil
	}
	if _, err := fmt.Fprintf(stdout, "recorded_request_deadline=%s expected_operation=%s no_new_native_operation=%t result_present=%t not_started_present=%t attempted=%t claimed=%t joined=%t cleaned=%t\n", progress.RequestDeadline.Format("2006-01-02T15:04:05.999999999Z07:00"), progress.ExpectedOperation, progress.NoNewNativeOperation, progress.ResultPresent, progress.NotStartedPresent, progress.Attempted, progress.Claimed, progress.Joined, progress.Cleaned); err != nil {
		return err
	}
	if progress.NotStartedExitCode != nil {
		if _, err := fmt.Fprintf(stdout, "recorded_not_started_exit_code=%d\n", *progress.NotStartedExitCode); err != nil {
			return err
		}
	}
	if progress.Result == nil {
		return nil
	}
	r := progress.Result
	_, err := fmt.Fprintf(stdout, "recorded_result_exit_code=%d has_upgrade_progress=%t phase_supported=%t recorded_phase=%s recorded_root_context_matches=%t recorded_capabilities_verified=%t recorded_operation=%s recorded_pending=%t\n", r.ExitCode, r.HasUpgradeProgress, r.PhaseSupported, r.Phase, r.RootContextMatches, r.CapabilitiesVerified, r.OperationID, r.Pending)
	return err
}
