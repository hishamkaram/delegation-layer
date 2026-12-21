package guifailure

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/readiness"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	guiresume "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/resume"
	guitarget "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/target"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func guiUpgradeUnknownOnly(err error) bool {
	return errors.Is(err, guiupgrade.ErrUnknown) && prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, guiupgrade.ErrUnknown) || errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded)
	})
}

func guiUpgradeRefusalPublicError(err error) (string, string, int, bool) {
	if readiness.RequiredOnly(err) {
		return "gateway_native_readiness_required", "inspect_same_profile", 1, true
	}
	if reason, pure := guiresume.GUIUpgradeResumeRefusalReason(err); pure {
		switch reason {
		case guiresume.GUIUpgradeResumeAbsent:
			return "gateway_upgrade_resume_absent", "inspect_same_profile", 1, true
		case guiresume.GUIUpgradeResumeIncomplete:
			return "gateway_upgrade_resume_incomplete", "inspect_same_profile", 1, true
		case guiresume.GUIUpgradeResumeNotEligible:
			return "gateway_upgrade_resume_not_eligible", "inspect_same_profile", 1, true
		case guiresume.GUIUpgradeResumeUnsupported:
			return "gateway_upgrade_resume_unsupported", "inspect_same_profile", 1, true
		}
	}
	if kind, pure := guitarget.TargetFailureKind(err); pure {
		switch kind {
		case guitarget.TargetUnavailable:
			return "gateway_upgrade_target_unavailable", "inspect_same_profile", 1, true
		case guitarget.TargetChanged:
			return "gateway_upgrade_target_changed", "inspect_same_profile", 1, true
		}
	}
	return "", "", 0, false
}

func Project(err error) (string, string, int, bool) {
	if failure, next, code, matched := guiUpgradeRefusalPublicError(err); matched {
		return failure, next, code, true
	}

	var notStarted *guiupgrade.NotStartedError
	if errors.As(err, &notStarted) && notStarted.ExitCode > 0 && notStarted.ExitCode <= 255 && prooferr.AllErrorCauses(err, func(cause error) bool {
		var observed *guiupgrade.NotStartedError
		return errors.As(cause, &observed) && observed.ExitCode > 0 && observed.ExitCode <= 255
	}) {
		return "gateway_upgrade_not_started", "retry_gateway_upgrade_same_profile", 3, true
	}
	if guiUpgradeUnknownOnly(err) {
		return "gateway_upgrade_uncertain", "inspect_same_profile", 3, true
	}
	if errors.Is(err, guiupgrade.ErrRecord) {
		return "gateway_upgrade_record_invalid", "stop_and_report", 1, true
	}
	return "", "", 0, false
}
