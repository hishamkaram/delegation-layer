package container

import (
	"path/filepath"
)

// Path is stable per root, independent of the chosen source checkout.
func Path(root, rootID string) string {
	return filepath.Join(filepath.Dir(root), "."+filepath.Base(root)+".workspaces", rootID)
}
