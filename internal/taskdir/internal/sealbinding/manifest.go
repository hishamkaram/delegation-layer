package sealbinding

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
)

func Validate(seal *exitrecord.ProviderExitRecord, root, id string, predicate predicateref.PredicateRef, spec, meta string) error {
	if err := exitrecord.ValidateProviderExitRecord(seal); err != nil {
		return recordfault.Content(err)
	}
	if !seal.Predicate.Equal(predicate) {
		return recordfault.Content(task.ErrIncompatiblePredicate)
	}
	if seal.RootID != root || seal.TaskID != id || seal.SpecSHA256 != spec || seal.MetaSHA256 != meta {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func Required(meta *taskmeta.MetaRecord) []string {
	names := []string{"stderr", "stdout"}
	if meta.RequestedConfig.Interactive {
		names = append(names, "interaction")
	}
	return names
}

func Declarations(meta *taskmeta.MetaRecord, manifest []rawmanifest.RawManifestEntry) error {
	allowed := map[string]bool{}
	for _, name := range Required(meta) {
		allowed["raw/"+name] = true
	}
	for _, output := range meta.OutputArtifacts {
		allowed["raw/"+output.Name] = true
	}
	for _, entry := range manifest {
		if !allowed[entry.Path] {
			return fmt.Errorf("%w: undeclared raw artifact", task.ErrEvidenceFault)
		}
	}
	return nil
}
