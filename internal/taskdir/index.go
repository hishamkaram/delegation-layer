package taskdir

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/indexrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/dirscan"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prepared"
)

// IndexScan owns a directory descriptor. Next bounds enumeration work, not a
// portable resumable offset or an atomic snapshot. Close before its reader.
type IndexScan struct {
	mu     sync.Mutex
	reader *ReadOnlyStore
	dir    *os.File
	parent string
	done   bool
}

func (r *ReadOnlyStore) OpenIndexScan(ctx context.Context, kind indexrecord.IndexKind) (*IndexScan, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if err := r.checkReadContext(ctx); err != nil {
		return nil, err
	}
	family, err := kind.Directory()
	if err != nil {
		return nil, err
	}
	parent := filepath.Join(r.store.Root, family)
	dir, err := r.store.openDir(parent)
	if dirscan.Absent(err) {
		return &IndexScan{reader: r, parent: parent, done: true}, nil
	}
	if err != nil {
		return nil, err
	}
	return &IndexScan{reader: r, dir: dir, parent: parent}, nil
}

func (s *IndexScan) Next(ctx context.Context, limit int) ([]indexrecord.IndexCandidate, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := indexrecord.ValidateLimit(limit); err != nil {
		return nil, false, err
	}
	s.reader.store.mu.Lock()
	defer s.reader.store.mu.Unlock()
	if err := s.reader.checkReadContext(ctx); err != nil {
		return nil, false, err
	}
	if s.done {
		return nil, true, nil
	}
	names, err := s.dir.Readdirnames(limit)
	if errors.Is(err, io.EOF) {
		s.done, err = true, nil
	}
	values := make([]indexrecord.IndexCandidate, 0, len(names))
	for _, name := range names {
		if cancelErr := ctx.Err(); cancelErr != nil {
			return values, false, cancelErr
		}
		candidateErr := s.reader.store.requirePrivateDirectoryCandidate(s.parent, name, "index")
		// A task retired after enumeration is no longer a candidate.
		candidateErr = s.reader.store.classifyScanCandidate(ctx, s.parent, name, candidateErr)
		if prooferr.DecisionIs(candidateErr, taskretirement.ErrTaskPruned) {
			continue
		}
		values = append(values, indexrecord.IndexCandidate{ID: name, Err: candidateErr})
	}
	return values, s.done, err
}

func (s *IndexScan) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.done = true
	if s.dir == nil {
		return nil
	}
	err := s.dir.Close()
	s.dir = nil
	return err
}

// ReadTaskIndexMetadata validates the immutable record fragments only. Missing
// meta.json is a partial admission with unknown creation time. This is not a
// prepared-set proof: it does not read the brief, logs, guards or lifecycle.
func (r *ReadOnlyStore) ReadTaskIndexMetadata(ctx context.Context, id string) (_ indexrecord.IndexMetadata, resultErr error) {
	defer r.classifyTaskRead(ctx, id, &resultErr)
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if err := r.checkReadContext(ctx); err != nil {
		return indexrecord.IndexMetadata{}, err
	}
	if err := recordid.ValidateTaskID(id); err != nil {
		return indexrecord.IndexMetadata{}, err
	}
	td := &TaskDir{store: r.store, TaskID: id, Dir: filepath.Join(r.store.Root, "tasks", id)}
	data, err := r.store.readBytesContext(ctx, filepath.Join(td.Dir, "task.json"), controlrecord.MaxControlRecordSize)
	if err != nil {
		return indexrecord.IndexMetadata{}, err
	}
	request, err := prepared.DecodeRequest(td.store.RootID, td.TaskID, data)
	if err != nil {
		return indexrecord.IndexMetadata{}, err
	}
	value := indexrecord.FromRequest(id, &request, data)
	metaBytes, err := r.store.readBytesContext(ctx, filepath.Join(td.Dir, "meta.json"), controlrecord.MaxControlRecordSize)
	if dirscan.Absent(err) {
		return value, nil
	}
	if err != nil {
		return indexrecord.IndexMetadata{}, err
	}
	value, err = value.WithMetadata(td.store.RootID, &request, metaBytes)
	if err != nil {
		return indexrecord.IndexMetadata{}, err
	}
	return value, ctx.Err()
}

// IndexEntryExists checks presence only, never following the candidate leaf.
func (r *ReadOnlyStore) IndexEntryExists(ctx context.Context, kind indexrecord.IndexKind, id string) (bool, error) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	if err := r.checkReadContext(ctx); err != nil {
		return false, err
	}
	if err := recordid.ValidateTaskID(id); err != nil {
		return false, err
	}
	family, err := kind.Directory()
	if err != nil {
		return false, err
	}
	exists, err := r.store.entryExists(filepath.Join(r.store.Root, family, id))
	if dirscan.Absent(err) {
		return false, nil
	}
	return exists, err
}
