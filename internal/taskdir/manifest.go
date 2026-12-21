package taskdir

import (
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/sealbinding"
)

// admittedRawNames includes only declared optional outputs that were imported
// into raw. Unrelated directory contents can never become evidence.
func (td *TaskDir) admittedRawNames() ([]string, error) {
	_, meta, err := td.PreparedRecords()
	if err != nil {
		return nil, err
	}
	names := sealbinding.Required(meta)
	for _, output := range meta.OutputArtifacts {
		exists, err := td.store.exists(filepath.Join(td.Dir, "raw", output.Name))
		if err != nil {
			return nil, err
		}
		if exists {
			names = append(names, output.Name)
		}
	}
	return names, nil
}

func (td *TaskDir) validateManifestDeclarations(manifest []rawmanifest.RawManifestEntry) error {
	_, meta, err := td.PreparedRecords()
	if err != nil {
		return err
	}
	return sealbinding.Declarations(meta, manifest)
}
