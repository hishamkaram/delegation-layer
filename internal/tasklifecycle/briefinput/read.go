package briefinput

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/config"
	"golang.org/x/sys/unix"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func ReadBrief(path string) (data []byte, resultErr error) {
	if _, err := config.ValidateBriefFile(path); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	f, err := openBriefForRead(path)
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, f.Close()) }()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return nil, config.ErrBriefNotRegular
	}
	data, err = boundedio.ReadBounded(f, task.MaxBriefSize)
	if err != nil {
		return nil, err
	}
	final, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if final.Size() != opened.Size() || len(data) != int(opened.Size()) || !final.ModTime().Equal(opened.ModTime()) {
		return nil, errors.New("brief changed while it was being read")
	}
	if len(data) == 0 {
		return nil, config.ErrBriefEmpty
	}
	return data, nil
}

// ReadBriefInput resolves exactly one requested content source. Bytes are
// copied and bounded by the same request limit as a file; nil means absent.
func ReadBriefInput(path string, content []byte) ([]byte, error) {
	if content == nil {
		return ReadBrief(path)
	}
	if path != "" {
		return nil, errors.New("brief requires exactly one file or text source")
	}
	if len(content) == 0 {
		return nil, config.ErrBriefEmpty
	}
	if len(content) > task.MaxBriefSize {
		return nil, config.ErrBriefTooLarge
	}
	return append([]byte(nil), content...), nil
}

func openBriefForRead(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, unix.ELOOP) {
			return nil, config.ErrBriefNotRegular
		}
		return nil, &config.UnreachableError{Operand: "brief file", Refusal: config.ErrBriefUnavailable, Cause: err}
	}
	f := os.NewFile(uintptr(fd), path)
	if f == nil {
		return nil, errors.Join(errors.New("opening brief file descriptor"), unix.Close(fd))
	}
	info, err := f.Stat()
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	if !info.Mode().IsRegular() {
		return nil, errors.Join(config.ErrBriefNotRegular, f.Close())
	}
	return f, nil
}

func ReadForRequest(path string, req taskspec.TaskRecord) ([]byte, error) {
	briefPath, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	brief, err := ReadBrief(briefPath)
	if err != nil {
		return nil, err
	}
	if int64(len(brief)) != req.BriefLength || taskdigest.ComputeSHA256(brief) != req.BriefSHA256 {
		return nil, errors.New("brief changed after request preparation")
	}
	return brief, nil
}
