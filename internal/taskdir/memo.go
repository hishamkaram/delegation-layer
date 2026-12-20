package taskdir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/closurememo"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/dirscan"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/filedigest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/privatefile"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/stagename"

	"golang.org/x/sys/unix"
)

func (td *TaskDir) closureMemoPath() string {
	return filepath.Join(td.Dir, lifetimepath.Directory, closurememo.Name)
}

// closureMemoDirectories holds the two directories the memo binds, opened once
// so every leaf is a single openat from a validated private directory.
type closureMemoDirectories struct {
	task     *os.File
	lifetime *os.File
}

func (td *TaskDir) openClosureMemoDirectories() (closureMemoDirectories, error) {
	taskDir, err := td.store.openDir(td.Dir)
	if err != nil {
		return closureMemoDirectories{}, err
	}
	lifetimeDir, err := privatefile.OpenDirectoryAt(taskDir, lifetimepath.Directory, filepath.Join(td.Dir, lifetimepath.Directory))
	if task.RecordAbsent(err) {
		// A task that never started has no lifetime directory and no memo.
		return closureMemoDirectories{task: taskDir}, nil
	}
	if err != nil {
		return closureMemoDirectories{}, errors.Join(err, taskDir.Close())
	}
	return closureMemoDirectories{task: taskDir, lifetime: lifetimeDir}, nil
}

func (d closureMemoDirectories) close() error {
	err := d.task.Close()
	if d.lifetime != nil {
		err = errors.Join(err, d.lifetime.Close())
	}
	return err
}

// leaf resolves a bound name to its pinned parent and base name.
func (d closureMemoDirectories) leaf(name string) (*os.File, string) {
	directory, base := filepath.Split(name)
	if directory == "" {
		return d.task, base
	}
	return d.lifetime, base
}

// digest hashes one bound private record through its pinned parent. A missing
// record is returned as os.ErrNotExist for the caller to classify.
func (d closureMemoDirectories) digest(name string) (string, error) {
	parent, base := d.leaf(name)
	file, err := privatefile.OpenLeafAt(parent, base, filepath.Join(parent.Name(), base), unix.O_RDONLY)
	if err != nil {
		return "", err
	}
	if err = privatefile.Validate(file, false); err != nil {
		return "", errors.Join(err, file.Close())
	}
	digest, _, readErr := filedigest.Read(file, closurememo.Limit(name))
	return digest, errors.Join(readErr, file.Close())
}

// lifetimeInventory lists the proof-relevant lifetime names. The owner lock,
// memos of any version and recognized staging files are not evidence; any other
// unexpected entry is reported so the caller can defer to the canonical proof.
func (d closureMemoDirectories) lifetimeInventory(ctx context.Context) (names []string, unexpected bool, err error) {
	// A fresh descriptor gives each enumeration its own directory offset.
	directory, err := privatefile.OpenDirectoryAt(d.task, lifetimepath.Directory, d.lifetime.Name())
	if err != nil {
		return nil, false, err
	}
	err = dirscan.Scan(func() error { return ctx.Err() }, directory, func(name string) error {
		switch {
		case name == lifetimepath.OwnerLockName, closurememo.IsName(name), stagename.Recognized(name):
		case closurememo.Bindable(filepath.Join(lifetimepath.Directory, name)):
			names = append(names, filepath.Join(lifetimepath.Directory, name))
		default:
			unexpected = true
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	slices.Sort(names)
	return names, unexpected, nil
}

// readClosureMemo returns the decoded memo, or nil when none is recorded.
func (td *TaskDir) readClosureMemo(directories closureMemoDirectories) (*closurememo.Memo, error) {
	if directories.lifetime == nil {
		return nil, nil
	}
	file, err := privatefile.OpenLeafAt(directories.lifetime, closurememo.Name, td.closureMemoPath(), unix.O_RDONLY)
	if task.RecordAbsent(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = privatefile.Validate(file, false); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	data, readErr := boundedio.ReadControlRecord(file)
	if err = errors.Join(readErr, file.Close()); err != nil {
		return nil, err
	}
	var memo closurememo.Memo
	if err = controlrecord.DecodeStrict(data, &memo); err != nil {
		return nil, prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("closure memo: %w", err))
	}
	if err = memo.Validate(td.store.RootID, td.TaskID); err != nil {
		return nil, err
	}
	return &memo, nil
}

// closureMemoMatches reports whether every bound record still has its bound
// digest, every bound absence is still absent and the lifetime inventory is
// exactly the bound one. A mismatch is not a fault: valid evidence may have
// been added after the memo, so the caller runs the canonical proof instead.
func (td *TaskDir) closureMemoMatches(ctx context.Context, directories closureMemoDirectories, memo *closurememo.Memo) (bool, error) {
	inventory, unexpected, err := directories.lifetimeInventory(ctx)
	if err != nil || unexpected {
		return false, err
	}
	if !memo.MatchesInventory(inventory) {
		return false, nil
	}
	for _, record := range memo.Records {
		if err = ctx.Err(); err != nil {
			return false, err
		}
		digest, digestErr := directories.digest(record.Name)
		if task.RecordAbsent(digestErr) {
			return false, nil
		}
		if digestErr != nil {
			return false, digestErr
		}
		if digest != record.SHA256 {
			return false, nil
		}
	}
	for _, name := range memo.Absent {
		_, digestErr := directories.digest(name)
		if digestErr == nil {
			return false, nil
		}
		if !task.RecordAbsent(digestErr) {
			return false, digestErr
		}
	}
	return true, ctx.Err()
}

// newClosureMemo binds the evidence a canonical proof just validated. The
// caller still holds the task exclusions, so the bound bytes are the proven
// bytes; the candidate's own records are compared to make that explicit.
// newClosureMemo returns nil without error when the lifetime directory holds
// entries a memo cannot bind; the task then keeps using the canonical proof.
func (td *TaskDir) newClosureMemo(ctx context.Context, directories closureMemoDirectories, candidate *connectorClosureCandidate) (*closurememo.Memo, error) {
	if directories.lifetime == nil {
		return nil, fmt.Errorf("%w: lifetime closure has no lifetime directory", task.ErrEvidenceFault)
	}
	memo := &closurememo.Memo{
		SchemaVersion:   closurememo.SchemaVersion,
		RootID:          td.store.RootID,
		TaskID:          td.TaskID,
		Kind:            candidate.Kind,
		Reference:       candidate.Reference,
		ReferenceSHA256: taskdigest.ComputeSHA256(candidate.raw[candidate.Reference]),
		Records:         []closurememo.Record{},
		Absent:          []string{},
	}
	inventory, unexpected, err := directories.lifetimeInventory(ctx)
	if err != nil {
		return nil, err
	}
	if unexpected {
		// The canonical proof does not read unclassified entries, so it can
		// prove closure here, but a memo could not bind them. No memo.
		return nil, nil
	}
	if err = bindClosureMemo(ctx, memo, directories, closurememo.Names(inventory), candidate); err != nil {
		return nil, err
	}
	if err = memo.Validate(td.store.RootID, td.TaskID); err != nil {
		return nil, err
	}
	return memo, nil
}

// bindClosureMemo digests each name as present or absent and checks that every record
// the candidate proved is bound with exactly its proven bytes.
func bindClosureMemo(ctx context.Context, m *closurememo.Memo, directories closureMemoDirectories, names []string, candidate *connectorClosureCandidate) error {
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		digest, err := directories.digest(name)
		if task.RecordAbsent(err) && !closurememo.Required(name) {
			m.Absent = append(m.Absent, name)
			continue
		}
		if err != nil {
			return err
		}
		if raw, proven := candidate.raw[name]; proven && taskdigest.ComputeSHA256(raw) != digest {
			return fmt.Errorf("%w: closure evidence changed under task exclusions", task.ErrEvidenceFault)
		}
		m.Records = append(m.Records, closurememo.Record{Name: name, SHA256: digest})
	}
	for name := range candidate.raw {
		if !m.Binds(name) {
			return fmt.Errorf("%w: closure evidence is not bound", task.ErrEvidenceFault)
		}
	}
	return nil
}

// recordClosureMemo publishes a new memo create-once. The caller holds
// maintenance SH and the task exclusions, and has observed no existing memo.
// A failed write removes its own stage; a failure of that removal is
// reported separately from the write.
func (td *TaskDir) recordClosureMemo(ctx context.Context, memo *closurememo.Memo) (cleanupErr, writeErr error) {
	data, err := recordcodec.MarshalControl(memo)
	if err != nil {
		return nil, err
	}
	_, cleanupErr, writeErr = td.store.stageDerivedReaderOwnedContext(ctx, filepath.Join(td.Dir, lifetimepath.Directory), closurememo.Name, bytes.NewReader(data), td.store.faultInjector)
	return cleanupErr, writeErr
}
