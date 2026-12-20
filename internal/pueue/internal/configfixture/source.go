package configfixture

import (
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/managedconfig"
)

func ConfigYAML(base string) string {
	return managedconfig.YAML(base, filepath.Join(base, "run", "pueue.sock"))
}
