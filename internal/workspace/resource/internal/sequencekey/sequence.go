package sequencekey

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

const width = 20

// Name encodes a fixed-width reservation sequence in a journal key.
func Name(prefix string, sequence uint64, suffix string) string {
	return fmt.Sprintf("%s%0*d%s", prefix, width, sequence, suffix)
}

// Parse rejects noncanonical and zero sequences in a recognized family.
func Parse(name, prefix, suffix string) (uint64, bool, error) {
	if !strings.HasPrefix(name, prefix) {
		return 0, false, nil
	}
	stem := strings.TrimSuffix(strings.TrimPrefix(name, prefix), suffix)
	if len(stem) != width {
		return 0, true, task.ErrEvidenceFault
	}
	sequence, err := strconv.ParseUint(stem, 10, 64)
	if err != nil || sequence == 0 || Name(prefix, sequence, suffix) != name {
		return 0, true, task.ErrEvidenceFault
	}
	return sequence, true, nil
}
