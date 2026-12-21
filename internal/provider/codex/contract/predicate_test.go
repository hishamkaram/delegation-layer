package contract

import (
	"testing"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func TestHistoricalV3ContractHashesRemainImmutable(t *testing.T) {
	if taskdigest.ComputeSHA256([]byte(contractV3)) != "2d549451e555032a58bdd46fbb48a31fd0b57d17df0a6aa267c1d7d8ee3a6d18" {
		t.Fatal("historical read-only v3 contract changed")
	}
	if taskdigest.ComputeSHA256([]byte(workspaceWriteContractV3)) != "68a71daf9ad69ef5864b7402ca96fd4bf48f3e972cd71f8949c63f6b027fd7c2" {
		t.Fatal("historical workspace-write v3 contract changed")
	}
}
