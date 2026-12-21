package inputmanifest

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/filepaths"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Start struct {
	SHA256 string `json:"sha256"`
	Count  int    `json:"count"`
}

func Write(tx *taskdir.ControlTransaction, manifest *filemanifest.Manifest) error {
	if manifest == nil {
		return fmt.Errorf("missing input manifest")
	}
	digest, err := filemanifest.ManifestSHA256(*manifest)
	if err != nil {
		return err
	}
	if _, err = tx.Put("manifest.json", Start{SHA256: digest, Count: len(manifest.Entries)}); err != nil {
		return err
	}
	entries := append([]filemanifest.Entry(nil), manifest.Entries...)
	filemanifest.SortEntries(entries)
	for index, entry := range entries {
		if _, err = tx.Put(fmt.Sprintf("input-%05d.json", index), entry); err != nil {
			return err
		}
	}
	_, err = tx.Put("manifest-ready.json", Start{SHA256: digest, Count: len(manifest.Entries)})
	return err
}

func Read(tx *taskdir.ControlTransaction) (filemanifest.Manifest, error) {
	var start Start
	if err := tx.Read("manifest-ready.json", &start); err != nil {
		return filemanifest.Manifest{}, err
	}
	if start.Count < 0 || start.Count > filepaths.MaxEntries {
		return filemanifest.Manifest{}, tx.Refuse(task.ErrEvidenceFault)
	}
	manifest := filemanifest.Manifest{Entries: make([]filemanifest.Entry, 0, start.Count)}
	for index := 0; index < start.Count; index++ {
		var entry filemanifest.Entry
		if err := tx.Read(fmt.Sprintf("input-%05d.json", index), &entry); err != nil {
			// The ready record requires this entry. Its absence is a
			// verdict on that record only once the transaction proves it.
			if task.RecordAbsent(err) {
				err = tx.Refuse(prooferr.Classify(task.ErrEvidenceFault, err))
			}
			return filemanifest.Manifest{}, err
		}
		manifest.Entries = append(manifest.Entries, entry)
	}
	digest, err := filemanifest.ManifestSHA256(manifest)
	if err != nil {
		return filemanifest.Manifest{}, err
	}
	if digest != start.SHA256 {
		return filemanifest.Manifest{}, tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	return manifest, nil
}
