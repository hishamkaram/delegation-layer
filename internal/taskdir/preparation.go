package taskdir

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prepared"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
)

func (td *TaskDir) prepareSetContext(ctx context.Context, brief, reqData, metaData []byte) error {
	guarded, err := td.launchGuarded()
	if err != nil {
		return err
	}
	records := []struct {
		name   string
		data   []byte
		exists bool
	}{{"brief.md", brief, false}, {"task.json", reqData, false}, {"meta.json", metaData, false}}
	// Validate all available fragments before adding any missing immutable record.
	for index, record := range records {
		exists, matchErr := td.validatePreparedRecord(record.name, record.data, guarded)
		if matchErr != nil {
			return td.store.visibleRecordRefusal(td.Dir, matchErr)
		}
		records[index].exists = exists
	}
	missing := make([]independentRecord, 0, len(records))
	for _, record := range records {
		if !record.exists {
			missing = append(missing, independentRecord{name: record.name, data: record.data})
		}
	}
	if len(missing) > 0 {
		// The prepared records are independent immutable fragments: validation
		// above accepts any durable subset, so they share one batch barrier.
		cleanupErr, publishErr := td.store.publishIndependentRecordsContext(ctx, td.Dir, missing)
		if err = errors.Join(publishErr, cleanupErr); err != nil {
			return err
		}
	} else if err = td.store.acknowledgeDirectory(td.Dir); err != nil {
		// Nothing was published, so no barrier of this creation covers the
		// records it found: the task it reports as created is proven first.
		return err
	}
	_, _, _, _, err = td.loadAndValidatePreparedSetContext(ctx)
	return err
}

// CreationUnfinished reports that the task has its directory but not yet all of
// its prepared records, so nothing was submitted or launched for it. The
// creation still runs or was interrupted.
func (s *Store) CreationUnfinished(id string) (bool, error) {
	exists, err := s.TaskEntryExists(id)
	if err != nil || !exists {
		return false, err
	}
	dir := filepath.Join(s.Root, "tasks", id)
	prepared := true
	for _, name := range []string{"brief.md", "task.json", "meta.json"} {
		if exists, err = s.exists(filepath.Join(dir, name)); err != nil {
			return false, err
		}
		prepared = prepared && exists
	}
	if prepared {
		return false, nil
	}
	guarded, err := (&TaskDir{store: s, Dir: dir}).launchGuarded()
	return !guarded, err
}

// launchGuarded reports whether submission or launch began. Both follow a
// complete creation, so a prepared record missing beside a guard is damage,
// never an interrupted creation.
func (td *TaskDir) launchGuarded() (bool, error) {
	guarded := false
	for _, name := range []string{"submit.json", "provider.start"} {
		found, err := td.store.exists(filepath.Join(td.Dir, name))
		if err != nil {
			return false, err
		}
		guarded = guarded || found
	}
	return guarded, nil
}

func (td *TaskDir) validatePreparedRecord(name string, data []byte, guarded bool) (bool, error) {
	limit := int64(controlrecord.MaxControlRecordSize)
	if name == "brief.md" {
		limit = task.MaxBriefSize
	}
	existing, err := td.store.readBytes(filepath.Join(td.Dir, name), limit)
	return prepared.MatchFragment(name, existing, data, guarded, err)
}

// Matching preparation retries retain the stored incidental timestamp and bytes.
// Reusing an existing bounded record must not depend on the new timestamp's size.
// The admission-locked preparation still validates every fragment and guard.
func (s *Store) marshalPreparedMeta(id string, proposed *taskmeta.MetaRecord) ([]byte, error) {
	dir := filepath.Join(s.Root, "tasks", id)
	existing, err := s.readBytes(filepath.Join(dir, "meta.json"), controlrecord.MaxControlRecordSize)
	if task.RecordAbsent(err) {
		return recordcodec.MarshalControl(proposed)
	}
	if err != nil {
		return nil, s.visibleRecordRefusal(dir, err)
	}
	var saved taskmeta.MetaRecord
	if err = controlrecord.DecodeStrict(existing, &saved); err != nil {
		return nil, s.visibleRecordRefusal(dir, recordfault.Content(err))
	}
	if err = taskmeta.ValidateMetaRecord(&saved); err != nil {
		return nil, s.visibleRecordRefusal(dir, recordfault.Content(err))
	}
	if prepared.SameMetadata(saved, *proposed) {
		return existing, nil
	}
	return recordcodec.MarshalControl(proposed)
}
