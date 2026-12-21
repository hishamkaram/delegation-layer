package remoteuse

import (
	"crypto/sha256"
	"encoding/base32"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Record is an immutable dependency, not a cached consumer state.
// Retirement must read the consumer's canonical task and closure authorities.
type Record struct {
	Root   string `json:"root"`
	RootID string `json:"root_id"`
	TaskID string `json:"task_id"`
	Cwd    string `json:"cwd"`
}

func Name(use Record) (string, error) {
	if err := recordid.ValidateRootID(use.RootID); err != nil {
		return "", err
	}
	if err := recordid.ValidateTaskID(use.TaskID); err != nil {
		return "", err
	}
	if !filepath.IsAbs(use.Root) || !filepath.IsAbs(use.Cwd) || filepath.Clean(use.Root) != use.Root || filepath.Clean(use.Cwd) != use.Cwd {
		return "", task.ErrEvidenceFault
	}
	pair := struct {
		RootID string `json:"consumer_root_id"`
		TaskID string `json:"consumer_task_id"`
	}{use.RootID, use.TaskID}
	b, err := controlrecord.MarshalCanonical(pair)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return "use-" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:])) + ".json", nil
}

func OwnsInputWorkspace(root, rootID string, loc remotedata.Location, request taskspec.TaskRecord) bool {
	if loc.Root != root || loc.RootID != rootID || loc.TaskID != request.TaskID || loc.Role != remotedata.Destination || loc.Family != remotedata.Inputs || request.Remote == nil || request.Remote.InputSHA256 == "" || request.Remote.StorageLayout != loc.Layout {
		return false
	}
	workspace, err := remotedata.InputWorkspace(loc.Layout, loc.Root, loc.RootID, loc.TaskID)
	return err == nil && request.CanonicalCwd == workspace
}

func MatchDestination(request *taskspec.TaskRecord, loc remotedata.Location) error {
	if request.Remote == nil || request.Remote.StorageLayout != loc.Layout {
		return taskfault.ErrIdentityMismatch
	}
	if loc.Family == remotedata.Inputs {
		cwd, e := remotedata.InputWorkspace(loc.Layout, loc.Root, loc.RootID, loc.TaskID)
		if e != nil {
			return e
		}
		if request.Remote.InputSHA256 == "" || request.CanonicalCwd != cwd {
			return taskfault.ErrIdentityMismatch
		}
	} else if len(request.Remote.OutputPaths) == 0 {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
