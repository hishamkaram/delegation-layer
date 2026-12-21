package finiteprofile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Prepare(t *testing.T, td *taskdir.TaskDir, req *taskspec.TaskRecord) providerprofile.PreparedProfile {
	t.Helper()
	metaPath := filepath.Join(td.Dir, "meta.json")
	metaData, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	var meta metarecord.MetaRecord
	if err = json.Unmarshal(metaData, &meta); err != nil {
		t.Fatal(err)
	}
	providerExecutable, err := filepath.EvalSymlinks("/usr/bin/true")
	if err != nil {
		t.Fatal(err)
	}
	meta.ProviderExecutable = providerExecutable
	if metaData, err = controlrecord.MarshalCanonical(&meta); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(metaPath, metaData, 0o600); err != nil {
		t.Fatal(err)
	}
	return providerprofile.PreparedProfile{
		Plan:            execution.Plan{Executable: providerExecutable, Directory: req.CanonicalCwd, Predicate: predicateref.FixturePredicateRef()},
		ObservedVersion: "fixture-v2",
		Effective:       effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("app-test"))},
	}
}
