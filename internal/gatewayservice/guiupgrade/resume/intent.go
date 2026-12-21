package resume

import (
	"errors"

	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// GUIUpgradeResumeCurrentRequest is explicit accepted intent. Only the journal
// owner selects its target; callers cannot supply a target or Native operation.
type GUIUpgradeResumeCurrentRequest struct {
	Profile      string
	Root         string
	ExpectedRoot string
	SavedSource  guiupgrade.Source
	Accepted     bool
}

type GUIUpgradeResumeReason string

const (
	GUIUpgradeResumeAbsent      GUIUpgradeResumeReason = "absent"
	GUIUpgradeResumeIncomplete  GUIUpgradeResumeReason = "incomplete"
	GUIUpgradeResumeNotEligible GUIUpgradeResumeReason = "not_eligible"
	GUIUpgradeResumeUnsupported GUIUpgradeResumeReason = "unsupported"
)

// GUIUpgradeResumeRefusalError is a known pre-publication refusal, never pending.
type GUIUpgradeResumeRefusalError struct{ reason GUIUpgradeResumeReason }

func NewGUIUpgradeResumeRefusal(reason GUIUpgradeResumeReason) error {
	return &GUIUpgradeResumeRefusalError{reason: reason}
}

func (e *GUIUpgradeResumeRefusalError) Error() string {
	switch e.reason {
	case GUIUpgradeResumeAbsent:
		return "no retained GUI upgrade is available to resume"
	case GUIUpgradeResumeIncomplete:
		return "retained GUI upgrade lacks required result or closure evidence"
	case GUIUpgradeResumeNotEligible:
		return "retained GUI upgrade is outside the supported readiness-only resume state"
	case GUIUpgradeResumeUnsupported:
		return "Retained GUI upgrade recovery is supported only on macOS."
	default:
		return "retained GUI upgrade resume refused"
	}
}

// GUIUpgradeResumeRefusalReason classifies only one consistent pure refusal.
// Joined context, storage, record and other independent faults remain faults.
func GUIUpgradeResumeRefusalReason(err error) (GUIUpgradeResumeReason, bool) {
	var first *GUIUpgradeResumeRefusalError
	if !errors.As(err, &first) || first == nil {
		return "", false
	}
	switch first.reason {
	case GUIUpgradeResumeAbsent, GUIUpgradeResumeIncomplete, GUIUpgradeResumeNotEligible, GUIUpgradeResumeUnsupported:
	default:
		return "", false
	}
	if !prooferr.AllErrorCauses(err, func(cause error) bool {
		var refusal *GUIUpgradeResumeRefusalError
		return errors.As(cause, &refusal) && refusal != nil && refusal.reason == first.reason
	}) {
		return "", false
	}
	return first.reason, true
}

func (input GUIUpgradeResumeCurrentRequest) Validate(platform servicedef.Platform) error {
	if !input.Accepted {
		return servicedef.ErrConfiguration
	}
	if err := guiupgrade.ValidateSourceScope(input.Profile, input.Root, input.ExpectedRoot, input.SavedSource); err != nil {
		return err
	}
	if platform != servicedef.MacOS {
		return NewGUIUpgradeResumeRefusal(GUIUpgradeResumeUnsupported)
	}
	return nil
}

func Narrow(previous, requested guiupgrade.Request, result guiupgrade.Result, hasResult, complete bool) (guiupgrade.Request, error) {
	if !hasResult || !complete {
		return previous, NewGUIUpgradeResumeRefusal(GUIUpgradeResumeIncomplete)
	}
	requested.NoNewNativeOperation = true
	requested.UsePriorPATH(previous)
	allowed, err := guiupgrade.InitialRetainedCurrentTransition(previous, requested, result)
	if err != nil {
		return previous, err
	}
	if !allowed {
		return previous, NewGUIUpgradeResumeRefusal(GUIUpgradeResumeNotEligible)
	}
	return requested, nil
}
