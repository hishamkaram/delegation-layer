package rootrecord

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
)

func TestRootNamespaceMutationRequiredFeature(t *testing.T) {
	root := RootRecord{SchemaVersion: task.SchemaVersion, RootID: strings.Repeat("a", 32), CreatedAt: "2026-09-13T00:00:00Z", RequiredFeatures: []string{rootfeature.NamespaceAdmissionFeature, rootfeature.NamespaceMutationFeature}}
	if err := ValidateRootRecord(&root); err != nil {
		t.Fatal("current writer rejected mutation feature:", err)
	}
	root.RequiredFeatures = append(root.RequiredFeatures, "unknown-future-required-feature")
	if err := ValidateRootRecord(&root); !errors.Is(err, taskfault.ErrUnsupportedSchema) {
		t.Fatalf("writer ignored unknown required feature: %v", err)
	}
}
