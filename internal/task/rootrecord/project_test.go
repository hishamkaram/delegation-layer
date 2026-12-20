package rootrecord

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
)

func TestRootPathProjectFeatureRequiresAllConnectorFeatures(t *testing.T) {
	features := []string{rootfeature.NamespaceAdmissionFeature, rootfeature.NamespaceMutationFeature, rootfeature.WorkspaceConstrainedConnectorFeature, rootfeature.PathProjectConnectorFeature}
	root := RootRecord{SchemaVersion: task.SchemaVersion, RootID: strings.Repeat("a", 32), CreatedAt: "2026-09-13T00:00:00Z", RequiredFeatures: features}
	if err := ValidateRootRecord(&root); err != nil {
		t.Fatal("path-capable writer rejected current feature:", err)
	}
	for missing := range 3 {
		changed := root
		changed.RequiredFeatures = append(append([]string{}, features[:missing]...), features[missing+1:]...)
		if err := ValidateRootRecord(&changed); !errors.Is(err, recordfault.ErrUnsupportedSchema) {
			t.Fatalf("missing %s accepted: %v", features[missing], err)
		}
	}
}
