package contract

import (
	"testing"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestHistoricalV3ContractHashesRemainImmutable(t *testing.T) {
	if taskdigest.ComputeSHA256([]byte(contractV3)) != "2d549451e555032a58bdd46fbb48a31fd0b57d17df0a6aa267c1d7d8ee3a6d18" {
		t.Fatal("historical read-only v3 contract changed")
	}
	if taskdigest.ComputeSHA256([]byte(workspaceWriteContractV3)) != "68a71daf9ad69ef5864b7402ca96fd4bf48f3e972cd71f8949c63f6b027fd7c2" {
		t.Fatal("historical workspace-write v3 contract changed")
	}
}

// A recorded task keeps the predicate it was launched with, so the bytes of
// every contract are pinned. A change needs a new version, not a new digest.
func TestExecContractDigestsRemainImmutable(t *testing.T) {
	for _, test := range []struct {
		version   string
		reference func(string) predicateref.PredicateRef
		digests   map[string]string
	}{
		{"runtime-reported-v4", HistoricalV4ReferenceForMode, map[string]string{
			Mode:               "04ed00ac78083189161565364b8cd9a8e0c01c7019d1fd1480c2a5f35631ff86",
			WorkspaceWriteMode: "d32e48faaaa1cf8d2e34f27d6017afd72220d53e447d1759e681f0a358eb59f1",
			UnrestrictedMode:   "3fd02fcdf0db9dc4fffdc7828a79b02ffd9c112788ed2409351866d6d2394f75",
		}},
		{"runtime-reported-v5", ReferenceForMode, map[string]string{
			Mode:               "c59c3540cceeedcff9febd5037a26d4aa376c9087bfd5af4ca165e82096c1762",
			WorkspaceWriteMode: "ef8b73bc3006139f233e75ed98ac91db047558c2199ed18ac5ff4e2c82671c01",
			UnrestrictedMode:   "c99496147defefd9058aa664eecce6aecd278d43f2ddd2924f0cd5a54bc15fb4",
		}},
	} {
		for mode, digest := range test.digests {
			if reference := test.reference(mode); reference.Version != test.version || reference.SHA256 != digest {
				t.Errorf("%s %s contract changed: %+v", test.version, mode, reference)
			}
		}
	}
}
