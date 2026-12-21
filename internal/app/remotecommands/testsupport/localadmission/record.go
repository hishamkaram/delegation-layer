package localadmission

import (
	"context"

	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Recorder stands in for local task creation and counts it.
type Recorder struct{ admitted int }

func (r *Recorder) Admitted() int { return r.admitted }

func (r *Recorder) Probe(_ context.Context, _ taskdir.RootPin, _ remoteprotocol.Request, response remoteprotocol.Response) remoteprotocol.Response {
	return response
}

func (r *Recorder) Admit(_ context.Context, _ taskdir.RootPin, _ remoteprotocol.Request, _ *taskremote.RemoteBinding, response remoteprotocol.Response) remoteprotocol.Response {
	r.admitted++
	response.TaskRecord = "created"
	return response
}

func (r *Recorder) Observe(_ context.Context, _ taskdir.RootPin, _ remoteprotocol.Request, response remoteprotocol.Response, _ bool) remoteprotocol.Response {
	return response
}

func (r *Recorder) Retired(_ context.Context, _ taskdir.RootPin, _ remoteprotocol.Request, response remoteprotocol.Response, _ error) remoteprotocol.Response {
	return response
}
