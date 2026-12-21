package sealfixture

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
)

func New(t *testing.T, stdout []byte) *exitrecord.ProviderExitRecord {
	t.Helper()
	manifest := []rawmanifest.RawManifestEntry{
		{Path: "raw/stderr", Size: 0, SHA256: taskdigest.ComputeSHA256(nil)},
		{Path: "raw/stdout", Size: int64(len(stdout)), SHA256: taskdigest.ComputeSHA256(stdout)},
	}
	data, err := controlrecord.MarshalCanonical(manifest)
	if err != nil {
		t.Fatal(err)
	}
	return &exitrecord.ProviderExitRecord{
		SchemaVersion: task.SchemaVersion, RootID: strings.Repeat("1", 32), TaskID: strings.Repeat("2", 32),
		SpecSHA256: taskdigest.ComputeSHA256([]byte("spec")), MetaSHA256: taskdigest.ComputeSHA256([]byte("meta")),
		InvocationState: exitrecord.InvocationStarted, ExitCode: 0, Predicate: predicateref.FixturePredicateRef(),
		RawManifest: manifest, ManifestSHA256: taskdigest.ComputeSHA256(data), ClosedAt: "2026-09-13T00:00:00Z",
	}
}
