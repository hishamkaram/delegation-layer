package location

import (
	"path/filepath"
	"strings"

	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// DirectoryIdentity pins one owned directory through portable file identity
// evidence. The application obtains and compares these fields at the edge.
type DirectoryIdentity struct {
	Device uint64 `json:"device"`
	Inode  uint64 `json:"inode"`
}

func ValidateAbsoluteCleanPath(path string) error {
	if path == "" || strings.ContainsRune(path, 0) || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func PathWithin(root, path string) bool {
	if root == path {
		return true
	}
	relative, err := filepath.Rel(root, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)
}
