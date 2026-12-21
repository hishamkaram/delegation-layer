package waitinventory

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func Validate(names []string, latest uint64) error {
	intents := uint64(0)
	for _, name := range names {
		prefix := ""
		for _, candidate := range []string{"intent-", "assumption-", "publication-", "settlement-"} {
			if strings.HasPrefix(name, candidate) {
				prefix = candidate
				break
			}
		}
		if prefix == "" {
			continue
		}
		sequence, err := recordpath.IntentSequence("intent-" + strings.TrimPrefix(name, prefix))
		if err != nil || sequence > latest {
			return prooferr.Classify(task.ErrEvidenceFault, err)
		}
		if prefix == "intent-" {
			intents++
		}
	}
	if intents != latest {
		return task.ErrEvidenceFault
	}
	return nil
}
