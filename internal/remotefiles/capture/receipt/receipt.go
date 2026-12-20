package receipt

import (
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/filepaths"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
)

// Provenance describes the input and task whose post-closure workspace was
// observed. Capture does not claim exclusive authorship of an external cwd.
type Provenance struct {
	OriginRootID string `json:"origin_root_id"`
	RootID       string `json:"root_id"`
	TaskID       string `json:"task_id"`
	InputSHA256  string `json:"input_sha256"`
}

type CapturedFile struct {
	Reason     string          `json:"reason,omitempty"`
	CapturedAt string          `json:"captured_at,omitempty"`
	Path       string          `json:"path"`
	Status     string          `json:"status"`
	Entry      *manifest.Entry `json:"entry,omitempty"`
}

type Receipt struct {
	CompletedAt string         `json:"completed_at,omitempty"`
	Provenance  Provenance     `json:"provenance"`
	CapturedAt  string         `json:"captured_at"`
	Files       []CapturedFile `json:"files"`
}

// ValidateCapturedFile checks the relationship between an availability report
// and its immutable descriptor before a reader may select captured bytes.
func ValidateCapturedFile(file CapturedFile) error {
	if len(file.Reason) > 256 {
		return fmt.Errorf("capture reason exceeds bound")
	}
	if file.CapturedAt != "" {
		if _, err := time.Parse(time.RFC3339Nano, file.CapturedAt); err != nil {
			return err
		}
	}
	if err := filepaths.ValidatePath(file.Path); err != nil {
		return err
	}
	switch file.Status {
	case "absent", "rejected", "over_budget", "incomplete":
		if file.Entry != nil {
			return fmt.Errorf("unavailable file has a descriptor")
		}
		if file.Status != "absent" && file.Reason == "" {
			return fmt.Errorf("unavailable file has no reason")
		}
	case "captured":
		if file.Entry == nil || file.Entry.Path != file.Path {
			return fmt.Errorf("captured file descriptor does not match path")
		}
		return manifest.ValidateManifest(manifest.Manifest{Entries: []manifest.Entry{*file.Entry}})
	default:
		return fmt.Errorf("invalid capture availability %q", file.Status)
	}
	return nil
}
