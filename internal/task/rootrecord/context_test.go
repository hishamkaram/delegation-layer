package rootrecord

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskrootbinding "github.com/hishamkaram/delegation-layer/internal/task/rootbinding"
)

func TestRootContextBindingRequiresFeatureAndValidPhysicalOrigin(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	valid := taskrootbinding.RootContextBinding{Version: 1, Root: root, Origin: taskrootbinding.RootContextCoordinates{Device: 7, Inode: 11}, Accepted: taskrootbinding.RootContextCoordinates{Device: 8, Inode: 11}, Challenge: strings.Repeat("a", 64), ConfirmedAt: "2026-11-20T00:00:00Z"}
	base := RootRecord{SchemaVersion: task.SchemaVersion, RootID: strings.Repeat("1", 32), CreatedAt: valid.ConfirmedAt}
	if err := ValidateRootRecord(&base); err != nil {
		t.Fatal(err)
	}
	base.ContextBinding, base.RequiredFeatures = &valid, []string{taskrootbinding.RootContextBindingFeature}
	if err := ValidateRootRecord(&base); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"missing-feature", "missing-binding", "version", "replacement-inode", "zero-inode", "unclean-path", "challenge", "timestamp"} {
		t.Run(name, func(t *testing.T) {
			binding, record := valid, base
			record.ContextBinding = &binding
			switch name {
			case "missing-feature":
				record.RequiredFeatures = nil
			case "missing-binding":
				record.ContextBinding = nil
			case "version":
				binding.Version = 2
			case "replacement-inode":
				binding.Accepted.Inode++
			case "zero-inode":
				binding.Origin.Inode, binding.Accepted.Inode = 0, 0
			case "unclean-path":
				binding.Root = root + string(filepath.Separator) + "."
			case "challenge":
				binding.Challenge = "bad"
			case "timestamp":
				binding.ConfirmedAt = "bad"
			}
			if err := ValidateRootRecord(&record); err == nil {
				t.Fatalf("accepted invalid binding: %s", name)
			}
		})
	}
}
