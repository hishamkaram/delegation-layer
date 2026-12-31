package contract

import (
	"strings"
	"testing"

	clrevisionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/revisionfixture"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestAdvisoryRevisionsPinIdentityAndEveryContractEdit(t *testing.T) {
	for _, revision := range []struct {
		reference, scoped predicateref.PredicateRef
		version, digest   string
		scopedDigest      string
	}{
		{AdvisoryReference(Mode), ScopedReference(Mode), "native-permissions-v5", clrevisionfixture.AdvisoryReadDigest, clrevisionfixture.ScopedReadDigest},
		{AdvisoryReference(WorkspaceWriteMode), ScopedReference(WorkspaceWriteMode), "native-permissions-v6", clrevisionfixture.AdvisoryWriteDigest, clrevisionfixture.ScopedWriteDigest},
		{AdvisoryInteractionReference(Mode), ScopedInteractionReference(Mode), "interactive-v6", clrevisionfixture.AdvisoryReadInteractiveDigest, clrevisionfixture.ScopedReadInteractiveDigest},
		{AdvisoryInteractionReference(WorkspaceWriteMode), ScopedInteractionReference(WorkspaceWriteMode), "interactive-v6", clrevisionfixture.AdvisoryWriteInteractiveDigest, clrevisionfixture.ScopedWriteInteractiveDigest},
	} {
		if revision.reference.Version != revision.version || revision.reference.SHA256 != revision.digest || revision.scoped.SHA256 != revision.scopedDigest {
			t.Fatalf("revision identity changed: current=%+v scoped=%+v", revision.reference, revision.scoped)
		}
	}
	for mode, edits := range map[string][]contractEdit{
		Mode:               append(advisoryReadOnlyEdits(), advisoryCompletionEdits()...),
		WorkspaceWriteMode: append(advisoryWorkspaceWriteEdits(), advisoryCompletionEdits()...),
	} {
		requireContractEdits(t, mode, scopedNativeContract(mode), AdvisoryNativeContractForMode(mode), edits)
	}
	requireContractEdits(t, "interactive", scopedInteractionContract, advisoryInteractionContract(), advisoryInteractionEdits())
}

func TestFollowUpRevisionsPinIdentityAndEveryContractEdit(t *testing.T) {
	policy := contractEdit{
		old: "only the principal result is selected as the answer, follow-up answers are never selected",
		new: "without accepted nonempty root follow-up answers the principal payload is byte-exact",
	}
	quota := contractEdit{old: policy.old, new: "the rejection reports the constant diagnostic provider_quota_exhausted with field rate_limit_info and no provider value"}
	for _, revision := range []struct {
		mode, frozenVersion, version, digest string
	}{
		{Mode, "native-permissions-v5", "native-permissions-v6", clrevisionfixture.FollowUpReadDigest},
		{WorkspaceWriteMode, "native-permissions-v6", "native-permissions-v7", clrevisionfixture.FollowUpWriteDigest},
	} {
		reference := FollowUpReference(revision.mode)
		if reference.Version != revision.version || reference.SHA256 != revision.digest || followUpNativeContract(revision.mode) == AdvisoryNativeContractForMode(revision.mode) {
			t.Fatalf("follow-up revision identity changed: %+v", reference)
		}
		version := contractEdit{old: `"version":"` + revision.frozenVersion + `"`, new: `"version":"` + revision.version + `"`}
		requireContractEdits(t, revision.mode, AdvisoryNativeContractForMode(revision.mode), followUpNativeContract(revision.mode), []contractEdit{version, policy, quota})
		if strings.Contains(followUpNativeContract(revision.mode), policy.old) {
			t.Fatalf("%s follow-up contract retains the principal-only clause", revision.mode)
		}
	}
	for mode, digest := range map[string]string{Mode: clrevisionfixture.FollowUpReadInteractiveDigest, WorkspaceWriteMode: clrevisionfixture.FollowUpWriteInteractiveDigest} {
		if reference := FollowUpInteractionReference(mode); reference.Version != "interactive-v7" || reference.SHA256 != digest {
			t.Fatalf("interactive follow-up revision identity changed: %+v", reference)
		}
	}
	requireContractEdits(t, "interactive follow-up", advisoryInteractionContract(), interactionContract(), followUpInteractionEdits())
	if strings.Contains(interactionContract(), "; only the principal result is selected;") || !strings.Contains(interactionContract(), quota.new) {
		t.Fatal("interactive follow-up contract does not state the shared follow-up policy")
	}
}

// requireContractEdits requires every edit to match its frozen clause exactly
// once and to appear in the derived contract.
func requireContractEdits(t *testing.T, label, frozen, derived string, edits []contractEdit) {
	t.Helper()
	if frozen == derived {
		t.Fatalf("%s derived contract equals its frozen bytes", label)
	}
	for _, edit := range edits {
		if strings.Count(frozen, edit.old) != 1 || !strings.Contains(derived, edit.new) {
			t.Fatalf("%s edit does not apply exactly once: %q", label, edit.old)
		}
	}
}

// TestGuidanceRevisionPinsIdentityAndEveryContractEdit pins the current
// interactive revision and the frozen one it was derived from.
func TestGuidanceRevisionPinsIdentityAndEveryContractEdit(t *testing.T) {
	for _, revision := range []struct{ mode, retained, current string }{
		{Mode, clrevisionfixture.AuthenticationReadInteractiveDigest, clrevisionfixture.GuidanceReadInteractiveDigest},
		{WorkspaceWriteMode, clrevisionfixture.AuthenticationWriteInteractiveDigest, clrevisionfixture.GuidanceWriteInteractiveDigest},
	} {
		if reference := AuthenticationInteractionReference(revision.mode); reference.Version != "interactive-v8" || reference.SHA256 != revision.retained {
			t.Fatalf("retained interactive identity changed: %+v", reference)
		}
		if reference := InteractionReference(revision.mode); reference.Version != "interactive-v9" || reference.SHA256 != revision.current {
			t.Fatalf("guidance identity changed: %+v", reference)
		}
	}
	requireContractEdits(t, "interactive guidance", AuthenticationInteractionContract(), GuidanceInteractionContract(), guidanceInteractionEdits())
}
