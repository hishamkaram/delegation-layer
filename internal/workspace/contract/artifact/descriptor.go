package artifact

import (
	"path/filepath"
	"strings"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
)

const ArtifactLimit int64 = taskworkspace.MaxWorkspaceArtifactSize

// Artifact describes complete optional bytes, or their explicit omission.
type Artifact struct {
	Name      string `json:"name"`
	Length    int64  `json:"length"`
	SHA256    string `json:"sha256,omitempty"`
	Omitted   string `json:"omitted,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// ValidateArtifact owns the common descriptor shape. Capture additionally
// requires complete bytes; verification may retain an explicitly marked prefix.
func ValidateArtifact(artifact Artifact) error {
	if err := ValidateArtifactName(artifact.Name); err != nil {
		return err
	}
	if artifact.Length < 0 {
		return taskfault.ErrIdentityMismatch
	}
	if artifact.SHA256 != "" {
		if err := taskdigest.ValidateSHA256(artifact.SHA256); err != nil {
			return err
		}
	}
	return validateArtifactRetention(artifact)
}

func ValidateArtifactName(name string) error {
	if name == "" || name == "." || name == ".." || len(name) > 64 || filepath.Base(name) != name || strings.ContainsAny(name, "/\\\x00") {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func validateArtifactRetention(artifact Artifact) error {
	if artifact.Omitted != "" {
		if artifact.Omitted != "limit" || artifact.Length != 0 || artifact.SHA256 != "" || artifact.Truncated {
			return taskfault.ErrIdentityMismatch
		}
		return nil
	}
	if artifact.Length > ArtifactLimit || artifact.SHA256 == "" {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
