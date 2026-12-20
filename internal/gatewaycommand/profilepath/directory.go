package profilepath

import (
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/config"
)

func Directory(root, requested string) (string, error) {
	if requested == "" {
		requested = filepath.Join(root, "gateway")
	}
	profile, err := config.CanonicalizePath(requested)
	if err != nil {
		return "", err
	}
	// Native owns the rest of its root layout. Only the gateway subtree is
	// reserved for connector profiles; a profile cannot contain the task root.
	if config.PathsOverlap(root, profile) {
		relative, relErr := filepath.Rel(root, profile)
		if relErr != nil || (relative != "gateway" && !strings.HasPrefix(relative, "gateway"+string(filepath.Separator))) {
			return "", config.ErrRootWorkspaceOverlap
		}
	}
	return profile, nil
}
