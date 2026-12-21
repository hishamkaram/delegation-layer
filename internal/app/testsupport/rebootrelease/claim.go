package rebootrelease

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/sessionclaim"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
)

// RequireBusy proves the predecessor session claim is retained.
func RequireBusy(t *testing.T, successor *taskdir.TaskDir, req *taskspec.TaskRecord) {
	t.Helper()
	err := successor.ClaimSession(req.Provider, req.PriorSession.ConversationID)
	causeassert.Require(t, "successor claim", err, task.ErrSessionBusy)
}

func Path(root string, req *taskspec.TaskRecord) string {
	session := taskdigest.ComputeSHA256([]byte(req.Provider + ":" + req.PriorSession.ConversationID))
	return filepath.Join(root, "sessions", session, req.TaskID+".release.json")
}

func RequireNone(t *testing.T, root string, req *taskspec.TaskRecord, successor *taskdir.TaskDir) {
	t.Helper()
	if _, err := os.Lstat(Path(root, req)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("session release exists or is unreadable: %v", err)
	}
	RequireBusy(t, successor, req)
}

// RequireDigest reads the durable release record and requires the
// named handoff proof, then proves the successor may claim the session.
func RequireDigest(t *testing.T, root string, req *taskspec.TaskRecord, successor *taskdir.TaskDir, want string) {
	t.Helper()
	data, err := os.ReadFile(Path(root, req))
	if err != nil {
		t.Fatalf("session release unreadable: %v", err)
	}
	var release sessionclaim.SessionReleaseRecord
	if err = json.Unmarshal(data, &release); err != nil {
		t.Fatal(err)
	}
	if err = sessionclaim.ValidateSessionReleaseRecord(&release); err != nil || release.PredecessorEvidenceSHA256 != want {
		t.Fatalf("session release = %+v err=%v, want evidence %s", release, err, want)
	}
	if err = successor.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
		t.Fatalf("successor could not claim the released session: %v", err)
	}
}

func Digest[T *lifetimerecord.LifetimeTerminationRecord | *stoprecord.StopObservedRecord](t *testing.T, record T) string {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	return taskdigest.ComputeSHA256(data)
}
