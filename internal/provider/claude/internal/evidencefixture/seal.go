package evidencefixture

import (
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
)

const (
	claudeTestSpecHash = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	claudeTestMetaHash = "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
)

func Seal(stdout []byte, ref predicateref.PredicateRef) exitrecord.ProviderExitRecord {
	manifest := []rawmanifest.RawManifestEntry{
		{Path: "raw/stderr", Size: 0, SHA256: taskdigest.ComputeSHA256(nil)},
		{Path: "raw/stdout", Size: int64(len(stdout)), SHA256: taskdigest.ComputeSHA256(stdout)},
	}
	data, err := controlrecord.MarshalCanonical(manifest)
	if err != nil {
		panic(err)
	}
	return exitrecord.ProviderExitRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        clsessionfixture.RootID, TaskID: clsessionfixture.TaskID,
		SpecSHA256: claudeTestSpecHash, MetaSHA256: claudeTestMetaHash,
		InvocationState: exitrecord.InvocationStarted, ExitCode: 0,
		Predicate: ref, RawManifest: manifest,
		ManifestSHA256: taskdigest.ComputeSHA256(data), ClosedAt: "2026-09-13T00:00:00Z",
	}
}
