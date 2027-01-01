package testsupport

import (
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
)

// Seal returns the exit record of a run that printed stdout and ended normally.
func Seal(reference predicateref.PredicateRef, stdout []byte) exitrecord.ProviderExitRecord {
	manifest := []rawmanifest.RawManifestEntry{
		{Path: "raw/stderr", SHA256: taskdigest.ComputeSHA256(nil)},
		{Path: "raw/stdout", Size: int64(len(stdout)), SHA256: taskdigest.ComputeSHA256(stdout)},
	}
	encoded, err := controlrecord.MarshalCanonical(manifest)
	if err != nil {
		panic(err)
	}
	return exitrecord.ProviderExitRecord{
		SchemaVersion:   task.SchemaVersion,
		RootID:          strings.Repeat("1", 32),
		TaskID:          strings.Repeat("2", 32),
		SpecSHA256:      strings.Repeat("a", 64),
		MetaSHA256:      strings.Repeat("b", 64),
		InvocationState: exitrecord.InvocationStarted,
		Predicate:       reference,
		RawManifest:     manifest,
		ManifestSHA256:  taskdigest.ComputeSHA256(encoded),
		ClosedAt:        time.Now().UTC().Format(time.RFC3339Nano),
	}
}
