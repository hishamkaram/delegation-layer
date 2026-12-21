package evidencefixture

import (
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	pifixture "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
)

func Seal(ref predicateref.PredicateRef, stdout, stderr []byte) exitrecord.ProviderExitRecord {
	manifest := []rawmanifest.RawManifestEntry{
		{Path: "raw/stderr", Size: int64(len(stderr)), SHA256: taskdigest.ComputeSHA256(stderr)},
		{Path: "raw/stdout", Size: int64(len(stdout)), SHA256: taskdigest.ComputeSHA256(stdout)},
	}
	encoded, err := controlrecord.MarshalCanonical(manifest)
	if err != nil {
		panic(err)
	}
	return exitrecord.ProviderExitRecord{
		SchemaVersion:   task.SchemaVersion,
		RootID:          pifixture.RootID,
		TaskID:          pifixture.TaskID,
		SpecSHA256:      strings.Repeat("a", 64),
		MetaSHA256:      strings.Repeat("b", 64),
		InvocationState: exitrecord.InvocationStarted,
		ExitCode:        0,
		Predicate:       ref,
		RawManifest:     manifest,
		ManifestSHA256:  taskdigest.ComputeSHA256(encoded),
		ClosedAt:        time.Now().UTC().Format(time.RFC3339Nano),
	}
}
