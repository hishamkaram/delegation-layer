package recordpath

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func IntentName(sequence uint64) string { return fmt.Sprintf("intent-%020d.json", sequence) }

func IntentSequence(name string) (uint64, error) {
	raw := strings.TrimSuffix(strings.TrimPrefix(name, "intent-"), ".json")
	sequence, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || sequence == 0 || name != IntentName(sequence) {
		return 0, prooferr.Classify(task.ErrEvidenceFault, err)
	}
	return sequence, nil
}
