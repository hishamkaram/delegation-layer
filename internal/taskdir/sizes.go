package taskdir

import (
	"context"
	"os"
	"path/filepath"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
)

// A size check lets a report skip reading the output. It never decides that
// output is faulty: on any doubt it answers false, and the caller's digest
// check then reads the output and reports the actual cause.

// outcomeSizesMatch needs the seal, the only record of captured output sizes.
// Its manifest counts only when it is the one the outcome was published from.
func (td *TaskDir) outcomeSizesMatch(ctx context.Context, outcome *taskoutcome.OutcomeRecord, meta *taskmeta.MetaRecord, specHash, metaHash string) bool {
	seal, err := td.readSealMetadata(ctx, meta.Predicate, specHash, metaHash)
	if err != nil {
		return false
	}
	manifest, err := controlrecord.MarshalCanonical(seal.RawManifest)
	if err != nil || taskdigest.ComputeSHA256(manifest) != outcome.EvidenceSHA256 {
		return false
	}
	return td.namesSealedOutput(seal.RawManifest) && td.sealedSizesMatch(seal.RawManifest) &&
		td.sizeMatches(outcome.Payload.Basename, outcome.Payload.Length)
}

// namesSealedOutput reports whether the captured files are still exactly the
// sealed ones, as the digest check requires.
func (td *TaskDir) namesSealedOutput(manifest []rawmanifest.RawManifestEntry) bool {
	names, err := td.admittedRawNames()
	if err != nil {
		return false
	}
	slices.Sort(names)
	return slices.EqualFunc(names, manifest, func(name string, entry rawmanifest.RawManifestEntry) bool {
		return "raw/"+name == entry.Path
	})
}

func (td *TaskDir) sealedSizesMatch(manifest []rawmanifest.RawManifestEntry) bool {
	for _, entry := range manifest {
		if !td.sizeMatches(entry.Path, entry.Size) {
			return false
		}
	}
	return true
}

func (td *TaskDir) sizeMatches(name string, size int64) bool {
	file, err := td.store.openFile(filepath.Join(td.Dir, name), os.O_RDONLY)
	if err != nil {
		return false
	}
	info, err := file.Stat()
	return file.Close() == nil && err == nil && info.Size() == size
}
