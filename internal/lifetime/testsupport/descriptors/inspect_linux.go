package descriptors

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

func Inspect(_ context.Context, pid int, _ func(context.Context, *exec.Cmd) ([]byte, error)) (map[int]FileID, error) {
	base := "/proc/" + strconv.Itoa(pid) + "/fd"
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil, err
	}
	result := make(map[int]FileID)
	for _, entry := range entries {
		fd, parseErr := strconv.Atoi(entry.Name())
		if parseErr != nil {
			return nil, parseErr
		}
		var stat unix.Stat_t
		if err = unix.Stat(filepath.Join(base, entry.Name()), &stat); errors.Is(err, unix.ENOENT) {
			continue
		}
		if err != nil {
			return nil, err
		}
		result[fd] = FileID{Device: uint64(stat.Dev), Inode: stat.Ino}
	}
	return result, nil
}
