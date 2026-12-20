package contract

import (
	"strings"
	"testing"

	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func TestReferenceBindsImmutableContract(t *testing.T) {
	ref := Reference()
	if ref.Adapter != Provider || ref.Mode != Mode || ref.Version != authenticationPredicateVersion || ref.SHA256 != ContractDigest() {
		t.Fatalf("reference=%+v", ref)
	}
	if !strings.HasSuffix(Contract(), "\n") || taskdigest.ComputeSHA256([]byte(Contract())) != ref.SHA256 {
		t.Fatal("contract digest does not cover canonical bytes")
	}
	for _, id := range []string{clsessionfixture.UUID, strings.ToUpper(clsessionfixture.UUID)} {
		if !ValidSessionID(id) {
			t.Fatalf("valid UUID rejected: %q", id)
		}
	}
	for _, id := range []string{"", "latest", "123e4567-e89b-12d3-a456-42661417400z", "123e4567e89b12d3a456426614174000"} {
		if ValidSessionID(id) {
			t.Fatalf("invalid UUID accepted: %q", id)
		}
	}
}

func TestRelaxedRuntimeProbeGetsNewPredicateRevisions(t *testing.T) {
	tests := []struct {
		mode            string
		previousVersion string
		previousSHA256  string
		currentVersion  string
	}{
		{Mode, "native-permissions-v2", "c1695bb7e8d224016dc9a135fe4ef45fe1336ea4febced170a68c288b2bb4726", "native-permissions-v3"},
		{WorkspaceWriteMode, "native-permissions-v3", "a565a29f2ffec20b751bcd2433ad14fcacbd96e564b00f02fadbecb0bbf31d71", "native-permissions-v4"},
	}
	for _, testCase := range tests {
		t.Run(testCase.mode, func(t *testing.T) {
			previous := PreviousNativeProbeReferenceForMode(testCase.mode)
			relaxed := PreAttributionReferenceForMode(testCase.mode)
			if previous.Version != testCase.previousVersion || previous.SHA256 != testCase.previousSHA256 {
				t.Fatalf("previous predicate changed: %+v", previous)
			}
			if relaxed.Version != testCase.currentVersion || relaxed.Equal(previous) {
				t.Fatalf("relaxed probe was not versioned: previous=%+v current=%+v", previous, relaxed)
			}
			const probe = `"runtime_probe":{"required_flags":["--print"]}`
			if !strings.Contains(PreAttributionNativeContractForMode(testCase.mode), probe) || !strings.Contains(ContractForMode(testCase.mode), probe) {
				t.Fatalf("relaxed predicates do not bind their runtime probe: %s", ContractForMode(testCase.mode))
			}
		})
	}

	for _, testCase := range []struct {
		mode           string
		previousSHA256 string
		relaxedSHA256  string
	}{
		{Mode, "acb9e1cbfbb87d8f53ae29ab76bee5932336a8a9bbe1a2ba46308dd5d2e078de", "2273431acf65d449764663408ba8a68767171dc66d018bf04caa473d9c19b21e"},
		{WorkspaceWriteMode, "1fb4b8fc9543c937c91c7fa5035799204e263627dbc5689114e42e9021750e48", "0f9e15300bdf3491fcb40930864dc150e161ea2d476946ca75dc100f5c623c32"},
	} {
		t.Run("interactive/"+testCase.mode, func(t *testing.T) {
			previous := PreviousInteractionReference(testCase.mode)
			relaxed := PreAttributionInteractionReference(testCase.mode)
			if previous.Version != "interactive-v2" || previous.SHA256 != testCase.previousSHA256 || relaxed.Version != "interactive-v3" || relaxed.SHA256 != testCase.relaxedSHA256 || relaxed.Equal(previous) {
				t.Fatalf("interactive runtime probe was not versioned: previous=%+v current=%+v", previous, relaxed)
			}
		})
	}
}

func TestWorkspaceWriteReferenceRevisionsPreserveAcceptEditsContract(t *testing.T) {
	current := WorkspaceWriteReference()
	historical := LegacyNativeReferenceForMode(WorkspaceWriteMode)
	if current.Equal(historical) || current.Version != authenticationWorkspaceWritePredicateVersion || historical.Version != legacyNativeWorkspaceWritePredicateVersion {
		t.Fatalf("workspace-write references were not versioned: current=%+v historical=%+v", current, historical)
	}
	if !strings.Contains(WorkspaceWriteContract(), "permissionMode=bypassPermissions") || !strings.Contains(nativeWorkspaceWriteContractV1, "permissionMode=acceptEdits") {
		t.Fatal("workspace-write predicate revisions do not retain their native permission modes")
	}
	if historical.SHA256 != taskdigest.ComputeSHA256([]byte(nativeWorkspaceWriteContractV1)) {
		t.Fatal("historical acceptEdits reference changed its contract bytes")
	}
}
