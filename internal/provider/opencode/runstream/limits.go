package runstream

import (
	"github.com/hishamkaram/delegation-layer/internal/task"
)

const (
	maxAnswerBytes   = task.MaxBriefSize
	answerChunkBytes = 32 * 1024
	maxUsageRows     = 1024
)
