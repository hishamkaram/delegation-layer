// Package manifest defines the wire descriptors for declared workspace bytes.
// The caller owns admission, lifecycle, journal persistence and serialization.
package manifest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/filepaths"
)

const (
	MaxTotalBytes int64 = 1 << 30
	MaxFileBytes  int64 = 256 << 20
)

type Entry struct {
	Path       string `json:"path"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256"`
	Executable bool   `json:"executable,omitempty"`
}

type Manifest struct {
	Entries []Entry `json:"entries"`
}

func ValidateCount(count int) error {
	if count > filepaths.MaxEntries {
		return fmt.Errorf("manifest exceeds %d entries", filepaths.MaxEntries)
	}
	return nil
}

// SortEntries orders caller-owned entries for both digest and journal encoding.
func SortEntries(entries []Entry) {
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
}

// ValidateManifest checks bounded file descriptors and their shared path set.
func ValidateManifest(manifest Manifest) error {
	if err := ValidateCount(len(manifest.Entries)); err != nil {
		return err
	}
	names := make([]string, 0, len(manifest.Entries))
	for _, entry := range manifest.Entries {
		names = append(names, entry.Path)
	}
	if err := filepaths.ValidateSelectors(names); err != nil {
		return err
	}
	var total int64
	for _, entry := range manifest.Entries {
		digest, err := hex.DecodeString(entry.SHA256)
		if err != nil || len(digest) != sha256.Size || strings.ToLower(entry.SHA256) != entry.SHA256 {
			return fmt.Errorf("invalid SHA256 for %q", entry.Path)
		}
		if entry.Size < 0 || entry.Size > MaxFileBytes {
			return fmt.Errorf("invalid size for %q", entry.Path)
		}
		total += entry.Size
		if total > MaxTotalBytes {
			return fmt.Errorf("manifest exceeds %d bytes", MaxTotalBytes)
		}
	}

	return nil
}

// ManifestSHA256 normalizes entry order before hashing. It does not mutate the
// caller's manifest. The hash is source-input evidence, not executable identity.
func ManifestSHA256(manifest Manifest) (string, error) {
	if err := ValidateManifest(manifest); err != nil {
		return "", err
	}
	entries := append([]Entry(nil), manifest.Entries...)
	SortEntries(entries)
	data, err := json.Marshal(Manifest{Entries: entries})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
