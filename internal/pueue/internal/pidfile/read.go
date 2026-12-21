package pidfile

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Read reports an absent file separately from malformed PID evidence.
func Read(path string) (pid int, present bool, resultErr error) {
	data, err := recordfile.Read(path, 128)
	if prooferr.DecisionIs(err, os.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("read private supervisor PID: %w", err))
	}
	text := strings.TrimSpace(string(data))
	pid, err = strconv.Atoi(text)
	if err != nil || pid <= 0 || strconv.Itoa(pid) != text {
		return 0, false, fmt.Errorf("%w: private supervisor PID is invalid", protocol.ErrBinding)
	}
	return pid, true, nil
}
