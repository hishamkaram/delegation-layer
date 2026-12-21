package feedback

import (
	"encoding/json"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uiresult "github.com/hishamkaram/delegation-layer/internal/tui/ui/result"
)

func Describe(result app.OperationResult) ui.Feedback {
	feedback := uiresult.Describe(result)
	var data []byte
	var err error
	if result.Remote != nil {
		data, err = json.MarshalIndent(result.Remote, "", "  ")
	} else {
		data, err = json.MarshalIndent(result.Response, "", "  ")
	}
	if err != nil {
		feedback.Err = err
		return feedback
	}
	feedback.Body += "\n\nControl details (result/log bytes are separate):\n" + string(data)
	return feedback
}
