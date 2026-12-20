package taskdir

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prepared"
)

// OpenBriefForExecution is the sole execution-only stdin capability. Its kernel
// descriptor is O_RDONLY and points to the exact validated immutable brief.
func (td *TaskDir) OpenBriefForExecution() (*os.File, error) {
	req, _, _, _, err := td.loadAndValidatePreparedSet()
	if err != nil {
		return nil, err
	}
	f, err := td.store.openFile(filepath.Join(td.Dir, "brief.md"), os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	err = prepared.VerifyExecutionBrief(f, req)
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

// ReadBrief returns the validated immutable brief for a continuation request.
// It is bounded by the same task brief limit used at creation and never
// exposes the execution-only writable path.
func (td *TaskDir) ReadBrief() ([]byte, error) {
	brief, err := td.loadAndValidatePreparedBrief()
	if err != nil {
		return nil, err
	}
	return append([]byte(nil), brief...), nil
}
