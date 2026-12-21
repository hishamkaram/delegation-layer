package taskview

import (
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/interactionview"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func FillInteraction(response *controlresponse.Envelope, td *taskdir.TaskDir) error {
	state, err := interactionview.ReadInteraction(td)
	if state != nil {
		response.Interaction = state
	}
	return err
}
