package commandinput

import (
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

type TaskReadArguments struct {
	Operation      string
	Request        taskread.Request
	DescriptorFile string
}
