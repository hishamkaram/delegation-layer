package contract

import (
	"strings"
	"testing"

	clrevisionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/revisionfixture"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

// unscopedRevisions pairs each mode's retained unscoped digest with the frozen
// scoped digest that shares its version string.
var unscopedRevisions = []struct {
	mode, version, frozen, scoped string
}{
	{Mode, "native-permissions-v4", clrevisionfixture.UnscopedReadDigest, clrevisionfixture.ScopedReadDigest},
	{WorkspaceWriteMode, "native-permissions-v5", clrevisionfixture.UnscopedWriteDigest, clrevisionfixture.ScopedWriteDigest},
}

func TestUnscopedRevisionsKeepFrozenIdentity(t *testing.T) {
	for _, revision := range unscopedRevisions {
		alias, scoped := UnscopedReference(revision.mode), ScopedReference(revision.mode)
		if alias.Adapter != Provider || alias.Mode != revision.mode || alias.Version != revision.version || alias.SHA256 != revision.frozen ||
			taskdigest.ComputeSHA256([]byte(unscopedNativeContract(revision.mode))) != revision.frozen {
			t.Fatalf("%s retained unscoped reference changed: %+v", revision.mode, alias)
		}
		requireScopedRevisionIdentity(t, revision.mode, revision.version, revision.scoped, alias)
		if !IsUnscopedReference(revision.mode, alias) || IsUnscopedReference(revision.mode, scoped) || IsUnscopedReference(clrevisionfixture.OtherMode(revision.mode), alias) {
			t.Fatalf("%s unscoped classification crossed a digest or mode", revision.mode)
		}
	}
}

// requireScopedRevisionIdentity requires the frozen scoped reference to keep
// the unscoped version string under its own pinned digest, and the current
// reference to use neither.
func requireScopedRevisionIdentity(t *testing.T, mode, version, digest string, alias predicateref.PredicateRef) {
	t.Helper()
	scoped := ScopedReference(mode)
	if scoped.Version != version || scoped.SHA256 != digest || scoped.SHA256 == alias.SHA256 ||
		taskdigest.ComputeSHA256([]byte(scopedNativeContract(mode))) != digest {
		t.Fatalf("%s scoped reference must keep the version string under its own digest: %+v", mode, scoped)
	}
	if current := ReferenceForMode(mode); current.Version == version || current.SHA256 == digest {
		t.Fatalf("%s current reference reused a frozen version or digest: %+v", mode, current)
	}
}

// TestUnscopedClassificationNeverMatchesTheZeroReference guards the zero
// reference, which equals the empty reference an unsupported mode yields.
func TestUnscopedClassificationNeverMatchesTheZeroReference(t *testing.T) {
	for _, mode := range []string{"", "read-write", "interactive"} {
		if !UnscopedReference(mode).Equal(predicateref.PredicateRef{}) || IsUnscopedReference(mode, predicateref.PredicateRef{}) {
			t.Fatalf("unsupported mode %q was given an unscoped revision", mode)
		}
	}
	if IsUnscopedReference(Mode, predicateref.PredicateRef{}) || IsUnscopedReference(WorkspaceWriteMode, predicateref.PredicateRef{}) {
		t.Fatal("the zero reference was classified as an unscoped revision")
	}
}

// TestUnscopedReadOnlyContractKeepsOriginalUnscopedText pins the frozen
// read-only bytes apart from the current ones: the original init clause and
// unscoped completion text, without the scoped read-only rewrite.
func TestUnscopedReadOnlyContractKeepsOriginalUnscopedText(t *testing.T) {
	frozen, current := unscopedNativeContract(Mode), scopedNativeContract(Mode)
	if len(frozen) != 4858 || taskdigest.ComputeSHA256([]byte(frozen)) != clrevisionfixture.UnscopedReadDigest || taskdigest.ComputeSHA256([]byte(current)) != clrevisionfixture.ScopedReadDigest {
		t.Fatalf("read-only contract bytes changed: frozen=%d bytes", len(frozen))
	}
	if !strings.Contains(frozen, "exactly one system/init object is required;") || !strings.Contains(frozen, unscopedCompletionAttributionContract) ||
		strings.Contains(frozen, scopedCompletionAttributionContract) || strings.Contains(frozen, "one initial system/init object") {
		t.Fatal("frozen read-only contract gained scoped text")
	}
	if strings.Contains(current, "exactly one system/init object is required;") || !strings.Contains(current, scopedCompletionAttributionContract) {
		t.Fatal("scoped read-only contract lost scoped text")
	}
}

func TestUnscopedInteractionRevisionsKeepFrozenIdentity(t *testing.T) {
	for mode, digest := range map[string]string{Mode: clrevisionfixture.UnscopedReadInteractive, WorkspaceWriteMode: clrevisionfixture.UnscopedWriteInteractive} {
		frozen, scoped := UnscopedInteractionReference(mode), ScopedInteractionReference(mode)
		if frozen.Version != "interactive-v4" || frozen.SHA256 != digest || scoped.Version != "interactive-v5" || scoped.SHA256 == digest {
			t.Fatalf("%s interactive references frozen=%+v scoped=%+v", mode, frozen, scoped)
		}
	}
}

func TestCurrentContractsStateMessageScopeAndInitialInit(t *testing.T) {
	for _, mode := range []string{Mode, WorkspaceWriteMode} {
		current, frozen := ContractForMode(mode), unscopedNativeContract(mode)
		for _, want := range []string{"root assistant or user events after a result", "nested agent messages", "parent_tool_use_id", "malformed before or after the principal result", "leading acknowledgement", "empty string result", "num_turns explicitly 0"} {
			if !strings.Contains(current, want) {
				t.Fatalf("%s contract omits %q", mode, want)
			}
		}
		if strings.Contains(frozen, "parent_tool_use_id") || strings.Contains(frozen, "root assistant") || strings.Contains(frozen, "leading acknowledgement") {
			t.Fatal("frozen unscoped contract gained message-scope text")
		}
		if !strings.Contains(interactionContract(), "nested agent message") || !strings.Contains(interactionContract(), "leading acknowledgements") ||
			strings.Contains(unscopedInteractionContract, "parent_tool_use_id") || strings.Contains(unscopedInteractionContract, "leading acknowledgement") {
			t.Fatal("interactive revisions do not state their own scope policy inline")
		}
	}
	read := ContractForMode(Mode)
	if strings.Contains(read, "exactly one system/init") || !strings.Contains(read, "one initial system/init object is required, and any later system/init is governed only by completion_attribution") {
		t.Fatalf("read-only contract misstates initialization: %s", read)
	}
}
