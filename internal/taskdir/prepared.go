package taskdir

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/startrecord"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prepared"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/startbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submission"
)

// preparedSetSnapshot is one validated observation of the immutable prepared
// records. A closure candidate read validates them once and lets the lifetime
// record validators it runs share that result instead of re-reading them.
type preparedSetSnapshot struct {
	request  taskspec.TaskRecord
	meta     taskmeta.MetaRecord
	specHash string
	metaHash string
}

// withPreparedSetSnapshot validates the prepared set once and serves that
// result to every prepared-set read inside operation. The snapshot belongs to
// this call: it is installed only when none is active and removed on return,
// so no observation outlives the read that validated it.
func (td *TaskDir) withPreparedSetSnapshot(ctx context.Context, operation func() error) error {
	if td.preparedSnapshot != nil {
		return operation()
	}
	request, meta, specHash, metaHash, err := td.loadAndValidatePreparedSetContext(ctx)
	if err != nil {
		return err
	}
	td.preparedSnapshot = &preparedSetSnapshot{request: *request, meta: *meta, specHash: specHash, metaHash: metaHash}
	defer func() { td.preparedSnapshot = nil }()
	return operation()
}

// loadAndValidatePreparedSet validates the current prepared set without
// retaining the brief: it streams the brief into its identity first.
func (td *TaskDir) loadAndValidatePreparedSet() (*taskspec.TaskRecord, *taskmeta.MetaRecord, string, string, error) {
	digest, length, err := td.store.readDigest(filepath.Join(td.Dir, "brief.md"), task.MaxBriefSize)
	if err != nil {
		return nil, nil, "", "", recordfault.Bounded(err)
	}
	return td.loadAndValidatePreparedSetWithReader(prepared.Brief{SHA256: digest, Length: length}, td.store.readBytes)
}

func (td *TaskDir) loadAndValidatePreparedSetContext(ctx context.Context) (*taskspec.TaskRecord, *taskmeta.MetaRecord, string, string, error) {
	if ctx == nil {
		return nil, nil, "", "", context.Canceled
	}
	if snapshot := td.preparedSnapshot; snapshot != nil {
		if err := ctx.Err(); err != nil {
			return nil, nil, "", "", err
		}
		request, meta := snapshot.request, snapshot.meta
		return &request, &meta, snapshot.specHash, snapshot.metaHash, nil
	}
	request, meta, specHash, metaHash, err := td.loadPreparedSetContext(ctx)
	// Local file reads complete synchronously. Recheck after guard validation
	// so a caller deadline can never produce a successful prepared-set proof.
	if err = errors.Join(err, ctx.Err()); err != nil {
		return nil, nil, "", "", err
	}
	return request, meta, specHash, metaHash, nil
}

func (td *TaskDir) loadPreparedSetContext(ctx context.Context) (*taskspec.TaskRecord, *taskmeta.MetaRecord, string, string, error) {
	digest, length, err := td.store.readDigestContext(ctx, filepath.Join(td.Dir, "brief.md"), task.MaxBriefSize)
	if err != nil {
		return nil, nil, "", "", recordfault.Bounded(err)
	}
	return td.loadAndValidatePreparedSetWithReader(prepared.Brief{SHA256: digest, Length: length}, func(path string, limit int64) ([]byte, error) {
		return td.store.readBytesContext(ctx, path, limit)
	})
}

// loadAndValidatePreparedBrief is the only prepared-set entry that retains
// the brief bytes; it validates them through the same canonical validator.
func (td *TaskDir) loadAndValidatePreparedBrief() ([]byte, error) {
	brief, err := td.store.readBytes(filepath.Join(td.Dir, "brief.md"), task.MaxBriefSize)
	if err != nil {
		return nil, err
	}
	observed := prepared.Brief{SHA256: taskdigest.ComputeSHA256(brief), Length: int64(len(brief))}
	if _, _, _, _, err = td.loadAndValidatePreparedSetWithReader(observed, td.store.readBytes); err != nil {
		return nil, err
	}
	return brief, nil
}

// loadAndValidatePreparedSetWithReader is the canonical prepared-set
// validator. Its caller has already read the brief into its identity.
func (td *TaskDir) loadAndValidatePreparedSetWithReader(brief prepared.Brief, read func(string, int64) ([]byte, error)) (*taskspec.TaskRecord, *taskmeta.MetaRecord, string, string, error) {
	reqBytes, err := read(filepath.Join(td.Dir, "task.json"), controlrecord.MaxControlRecordSize)
	if err != nil {
		return nil, nil, "", "", recordfault.Bounded(err)
	}
	metaBytes, err := read(filepath.Join(td.Dir, "meta.json"), controlrecord.MaxControlRecordSize)
	if err != nil {
		return nil, nil, "", "", recordfault.Bounded(err)
	}
	req, meta, specHash, metaHash, err := prepared.Decode(td.store.RootID, td.TaskID, reqBytes, metaBytes, brief)
	if err != nil {
		return nil, nil, "", "", err
	}
	if err = td.validateGuards(req, meta, specHash, metaHash); err != nil {
		return nil, nil, "", "", err
	}
	return req, meta, specHash, metaHash, nil
}

func (td *TaskDir) validateGuards(req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, specHash, metaHash string) error {
	if err := td.validateSubmitGuard(meta, specHash, metaHash); err != nil {
		return err
	}
	return td.validateStartGuard(req, specHash, metaHash)
}

func (td *TaskDir) validateSubmitGuard(meta *taskmeta.MetaRecord, specHash, metaHash string) error {
	var submit tasksubmit.SubmitRecord
	if err := td.store.readRecord(filepath.Join(td.Dir, "submit.json"), &submit); err == nil {
		return submission.Validate(&submit, td.store.RootID, td.TaskID, specHash, metaHash, meta)
	} else if !task.RecordAbsent(err) {
		return err
	}
	return nil
}

func (td *TaskDir) validateStartGuard(req *taskspec.TaskRecord, specHash, metaHash string) error {
	var start startrecord.ProviderStartRecord
	if err := td.store.readRecord(filepath.Join(td.Dir, "provider.start"), &start); err == nil {
		return startbinding.Validate(&start, req, td.store.RootID, td.TaskID, specHash, metaHash)
	} else if !task.RecordAbsent(err) {
		return err
	}
	return nil
}

// PreparedRecords returns the complete validated immutable request and binding.
func (td *TaskDir) PreparedRecords() (*taskspec.TaskRecord, *taskmeta.MetaRecord, error) {
	req, meta, _, _, err := td.loadAndValidatePreparedSet()
	return req, meta, err
}

// ProvePreparedRefusal protects an acting caller's early refusal on task
// records. A successful read is covered by the caller's later inspection
// or publication. Missing records and native I/O errors need no proof.
func (td *TaskDir) ProvePreparedRefusal(err error) error {
	return td.store.visibleRecordRefusal(td.Dir, err)
}

// ProvePreparedConflict reports a comparison against saved task records.
// The comparison itself can be an adapter-specific rejection. Never pass
// an I/O error or a validation error on caller input alone here.
func (td *TaskDir) ProvePreparedConflict(conflict error) error {
	if conflict == nil {
		return nil
	}
	if err := td.store.acknowledgeDirectory(td.Dir); err != nil {
		return err
	}
	return conflict
}

// ProvePreparedRead covers a set of task directory reads after the last
// guard, ownership and brief checks. On an early failure only a refusal
// based on a visible record needs proof.
func (td *TaskDir) ProvePreparedRead(err error) error {
	if err != nil {
		return td.ProvePreparedRefusal(err)
	}
	return td.store.acknowledgeDirectory(td.Dir)
}

// ProvePreparedRecords is PreparedRecords for a caller that acts on the
// records: one barrier of the task directory after the reads proves them.
// A failed barrier returns no records beside the uncertainty.
func (td *TaskDir) ProvePreparedRecords() (*taskspec.TaskRecord, *taskmeta.MetaRecord, error) {
	req, meta, err := td.PreparedRecords()
	if err = td.ProvePreparedRead(err); err != nil {
		return nil, nil, err
	}
	return req, meta, nil
}

// PreparedIdentity returns the exact validated on-disk byte identities. A
// caller must not reserialize decoded records to reconstruct these digests.
func (td *TaskDir) PreparedIdentity() (*taskspec.TaskRecord, *taskmeta.MetaRecord, string, string, error) {
	request, meta, specHash, metaHash, err := td.loadAndValidatePreparedSet()
	return request, meta, specHash, metaHash, err
}
