package logfile

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logrange"
	"golang.org/x/sys/unix"
)

func Read(file *os.File, offset, length int64) ([]byte, error) {
	data := make([]byte, int(length))
	n, err := file.ReadAt(data, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if int64(n) != length {
		return nil, logrange.ErrTruncated
	}
	return data, nil
}

func Identity(file *os.File, rootID, id, stream string) (os.FileInfo, string, error) {
	var stat unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &stat); err != nil {
		return nil, "", err
	}
	info, err := file.Stat()
	if err != nil {
		return nil, "", err
	}
	if stat.Nlink != 1 || !info.Mode().IsRegular() {
		return nil, "", task.ErrEvidenceFault
	}
	object := taskdigest.ComputeSHA256(fmt.Appendf(nil, "%s\x00%s\x00%s\x00%d\x00%d", rootID, id, stream, stat.Dev, stat.Ino))
	return info, object, nil
}
