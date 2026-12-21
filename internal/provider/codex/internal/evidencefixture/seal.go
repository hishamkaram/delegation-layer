package evidencefixture

import (
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
)

func Seal(stdout []byte, artifact *[]byte) exitrecord.ProviderExitRecord {
	return AlteredSeal(stdout, artifact, nil)
}

func AlteredSeal(stdout []byte, artifact *[]byte, alter func(*exitrecord.ProviderExitRecord)) exitrecord.ProviderExitRecord {
	manifest := []rawmanifest.RawManifestEntry{
		{Path: "raw/" + cxcontract.OutputName, Size: int64(lenOrZero(artifact)), SHA256: digestOrNil(artifact)},
		{Path: "raw/stderr", Size: 0, SHA256: taskdigest.ComputeSHA256(nil)},
		{Path: "raw/stdout", Size: int64(len(stdout)), SHA256: taskdigest.ComputeSHA256(stdout)},
	}
	if artifact == nil {
		manifest = manifest[1:]
	}
	data, err := controlrecord.MarshalCanonical(manifest)
	if err != nil {
		panic(err)
	}
	seal := exitrecord.ProviderExitRecord{
		SchemaVersion:   task.SchemaVersion,
		RootID:          RootID,
		TaskID:          TaskID,
		SpecSHA256:      SpecHash,
		MetaSHA256:      MetaHash,
		InvocationState: exitrecord.InvocationStarted,
		ExitCode:        0,
		Predicate:       cxcontract.Reference(),
		RawManifest:     manifest,
		ManifestSHA256:  taskdigest.ComputeSHA256(data),
		ClosedAt:        "2026-09-13T00:00:00Z",
	}
	if alter != nil {
		alter(&seal)
	}
	return seal
}
