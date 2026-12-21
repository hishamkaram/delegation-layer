package rawmanifest

import (
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// RawManifestEntry describes an immutable sealed raw output file.
type RawManifestEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// ValidateRawManifest validates raw manifest completeness, uniqueness, sorting, and digest.
func ValidateRawManifest(manifest []RawManifestEntry, manifestSHA256 string) error {
	if len(manifest) < 2 || len(manifest) > launchfiles.MaxOutputArtifacts+2 {
		return fmt.Errorf("%w: invalid raw manifest entry count", task.ErrEvidenceFault)
	}
	seenPaths := make(map[string]bool, len(manifest))
	for i, entry := range manifest {
		if err := validateRawEntry(entry); err != nil {
			return err
		}
		if i > 0 && manifest[i-1].Path >= entry.Path {
			return fmt.Errorf("%w: raw manifest paths are not strictly sorted and unique", task.ErrEvidenceFault)
		}
		seenPaths[entry.Path] = true
	}
	if !seenPaths["raw/stdout"] || !seenPaths["raw/stderr"] {
		return fmt.Errorf("%w: raw/stderr and raw/stdout are required", task.ErrEvidenceFault)
	}
	canonicalBytes, err := controlrecord.MarshalCanonical(manifest)
	if err != nil {
		return prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("marshaling manifest: %w", err))
	}
	if taskdigest.ComputeSHA256(canonicalBytes) != manifestSHA256 {
		return fmt.Errorf("%w: manifest digest mismatch", task.ErrEvidenceFault)
	}
	return nil
}

func validateRawEntry(entry RawManifestEntry) error {
	name, prefixed := strings.CutPrefix(entry.Path, "raw/")
	if !prefixed || entry.Size < 0 {
		return fmt.Errorf("%w: invalid raw entry path or size", task.ErrEvidenceFault)
	}
	if name != "stdout" && name != "stderr" {
		if err := launchfiles.ValidateArtifactName(name); err != nil {
			return prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("unsafe raw artifact name: %w", err))
		}
	}
	if err := taskdigest.ValidateSHA256(entry.SHA256); err != nil {
		return prooferr.Classify(task.ErrEvidenceFault, err)
	}
	return nil
}
