package gatewayservice

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

// GUIUpgradeResumeCurrentRequest is explicit accepted intent. Only the journal
// owner selects its target; callers cannot supply a target or Native operation.
type GUIUpgradeResumeCurrentRequest struct {
	Profile      string
	Root         string
	ExpectedRoot string
	SavedSource  GUIUpgradeSource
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
	if !task.AllErrorCauses(err, func(cause error) bool {
		var refusal *GUIUpgradeResumeRefusalError
		return errors.As(cause, &refusal) && refusal != nil && refusal.reason == first.reason
	}) {
		return "", false
	}
	return first.reason, true
}

func validateGUIUpgradeSourceScope(profile, root, expected string, source GUIUpgradeSource) error {
	for _, path := range []string{profile, root, source.Executable} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || !validText(path) {
			return ErrConfiguration
		}
	}
	if expected == "" || !utf8.ValidString(expected) || strings.IndexByte(expected, 0) >= 0 || source.Root != root || source.Context != expected {
		return ErrConfiguration
	}
	return nil
}

// ResumeRetainedGUIUpgradeCurrent permits only an exact initial narrowing or
// continuation of a previously constrained request. It cannot broaden authority.
func (m *Manager) ResumeRetainedGUIUpgradeCurrent(ctx context.Context, input GUIUpgradeResumeCurrentRequest) (GUIUpgradeResult, error) {
	if err := finite(ctx); err != nil {
		return GUIUpgradeResult{}, err
	}
	if !input.Accepted {
		return GUIUpgradeResult{}, ErrConfiguration
	}
	if err := validateGUIUpgradeSourceScope(input.Profile, input.Root, input.ExpectedRoot, input.SavedSource); err != nil {
		return GUIUpgradeResult{}, err
	}
	if m.config.Platform != MacOS {
		return GUIUpgradeResult{}, NewGUIUpgradeResumeRefusal(GUIUpgradeResumeUnsupported)
	}
	return m.runGUIUpgrade(ctx, input.Profile, func() (GUIUpgradeRequest, bool, error) { return m.prepareRetainedGUIUpgradeCurrent(ctx, input) })
}

func (m *Manager) prepareRetainedGUIUpgradeCurrent(ctx context.Context, input GUIUpgradeResumeCurrentRequest) (GUIUpgradeRequest, bool, error) {
	previous, found, err := m.activeGUIUpgrade()
	if err != nil {
		return GUIUpgradeRequest{}, false, err
	}
	if !found {
		return GUIUpgradeRequest{}, false, NewGUIUpgradeResumeRefusal(GUIUpgradeResumeAbsent)
	}
	requested := GUIUpgradeRequest{Profile: input.Profile, Root: input.Root, ExpectedRoot: input.ExpectedRoot, SavedSource: input.SavedSource, Executable: previous.Executable, Accepted: input.Accepted}
	if previous.NoNewNativeOperation && previous.ExpectedOperation == "" {
		return m.reconcileGUIUpgrade(ctx, requested, previous)
	}
	return m.prepareInitialRetainedGUIUpgradeCurrent(ctx, requested, previous)
}

func (m *Manager) prepareInitialRetainedGUIUpgradeCurrent(ctx context.Context, requested, previous GUIUpgradeRequest) (GUIUpgradeRequest, bool, error) {
	if requested.Profile != previous.Profile || requested.Root != previous.Root || requested.ExpectedRoot != previous.ExpectedRoot {
		return previous, false, NewGUIUpgradeSourceConflict(GUIConflictRetainedScope, GUIConflictScopeChanged)
	}
	if requested.SavedSource != previous.SavedSource {
		return previous, false, NewGUIUpgradeSourceConflict(GUIConflictRetainedSource, GUIConflictSavedSourceChanged)
	}
	outcome, err := m.committedGUIOutcome(previous)
	if err != nil {
		return previous, false, err
	}
	complete, err := m.retainedCurrentMarkersComplete(previous)
	if err != nil {
		return previous, false, err
	}
	if !outcome.hasResult || !complete {
		return previous, false, NewGUIUpgradeResumeRefusal(GUIUpgradeResumeIncomplete)
	}
	requested.NoNewNativeOperation = true
	requested.RuntimePATH, requested.PATHSource = previous.RuntimePATH, "prior_receipt"
	allowed, err := initialRetainedCurrentTransition(previous, requested, outcome.result)
	if err != nil {
		return previous, false, err
	}
	if !allowed {
		return previous, false, NewGUIUpgradeResumeRefusal(GUIUpgradeResumeNotEligible)
	}
	return m.publishGUIUpgrade(ctx, requested, previous.Invocation)
}

func (m *Manager) retainedCurrentMarkersComplete(request GUIUpgradeRequest) (bool, error) {
	complete := true
	for _, name := range []string{"attempted", "claim", "joined", "cleaned"} {
		found, err := m.guiMarker(request, name)
		if err != nil {
			return false, err
		}
		complete = complete && found
	}
	return complete, nil
}

// initialRetainedCurrentTransition is the one pure authority for the initial
// narrowing, including crash recovery's recognition of its published successor.
// Fresh IDs/deadlines differ; scope, saved source, target and captured PATH do not.
func initialRetainedCurrentTransition(previous, next GUIUpgradeRequest, result GUIUpgradeResult) (bool, error) {
	if previous.NoNewNativeOperation || previous.ExpectedOperation != "" || result.ExitCode != 1 || result.Pending || result.OperationID != "" || result.Phase != "" {
		return false, nil
	}
	if !sameRetainedCurrentIntent(previous, next) {
		return false, nil
	}
	value, err := result.publicUpgrade()
	if err != nil {
		return false, errors.Join(ErrGUIUpgradeRecord, err)
	}
	progress := value.Upgrade
	return progress != nil && progress.Phase == "supervisor_transition" && progress.Supervisor == (guiPublicUpgradeSupervisor{}) && !progress.Native.RootContextMatches && !progress.Native.CapabilitiesVerified, nil
}

func sameRetainedCurrentIntent(previous, next GUIUpgradeRequest) bool {
	return next.Profile == previous.Profile && next.Root == previous.Root && next.ExpectedRoot == previous.ExpectedRoot && next.SavedSource == previous.SavedSource && next.Executable == previous.Executable && next.RuntimePATH == previous.RuntimePATH && next.PATHSource == "prior_receipt" && next.Accepted == previous.Accepted && next.NoNewNativeOperation && next.ExpectedOperation == ""
}
