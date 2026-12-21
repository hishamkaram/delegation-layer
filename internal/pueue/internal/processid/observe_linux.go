//go:build linux

package processid

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"golang.org/x/sys/unix"
)

func isLinuxPrivateProcessAbsentError(err error) bool {
	return errors.Is(err, unix.ESRCH) || task.RecordAbsent(err)
}

func ObserveNative(pid int) (Observation, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if isLinuxPrivateProcessAbsentError(err) {
		return Observation{}, nil
	}
	if err != nil {
		return Observation{}, fmt.Errorf("read private supervisor process identity: %w", err)
	}
	return parseLinuxPrivateProcessStat(data)
}

func parseLinuxPrivateProcessStat(data []byte) (Observation, error) {
	text := strings.TrimSpace(string(data))
	closing := strings.LastIndex(text, ")")
	if closing < 0 || closing+2 > len(text) || text[closing+1] != ' ' {
		return Observation{}, errors.New("private supervisor process stat is malformed")
	}
	fields := strings.Fields(text[closing+2:])
	// The suffix begins at proc(5) field 3 (state); starttime is field 22.
	if len(fields) <= 19 || len(fields[0]) != 1 {
		return Observation{}, errors.New("private supervisor process stat is incomplete")
	}
	if fields[0] == "Z" {
		return Observation{}, nil
	}
	start, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil || strconv.FormatUint(start, 10) != fields[19] {
		return Observation{}, errors.New("private supervisor process start token is invalid")
	}
	return Observation{Present: true, StartToken: "linux:" + fields[19]}, nil
}
