package taskreadcommand

import (
	"context"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/nativeview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentqueue"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentview"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/controlinput"

	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

type Runtime struct {
	Input       io.Reader
	Registry    func() predicate.Registry
	Queue       func(string) currentqueue.NativeCurrentQueue
	Catalog     commonprovider.Catalog
	Environment []string
}

func (r Runtime) Read(ctx context.Context, a commandinput.Values) (result controlresponse.Envelope, exitCode int, resultErr error) {
	response := controlresponse.New("task-read")
	ctx, cancel := context.WithTimeout(ctx, a.Connector.ControlTimeout)
	defer cancel()
	request := a.TaskRead.Request
	if request.Operation == taskread.Result {
		var descriptor taskpayload.PayloadDescriptor
		if err := controlinput.ReadJSON(ctx, a.TaskRead.DescriptorFile, r.Input, &descriptor); err != nil {
			return nativeview.Failure(response, taskread.Failure(taskread.InvalidRequest, "descriptor", err))
		}
		request.Descriptor = &descriptor
	}
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return nativeview.Failure(response, taskread.Classify("root", err))
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, r.Registry())
	if err != nil {
		return nativeview.Failure(response, taskread.Classify("root", err))
	}
	defer func() {
		result, exitCode, resultErr = nativeview.AfterClose(result, exitCode, resultErr, reader.Close())
	}()
	response.RootID, response.TaskID = reader.RootID(), request.TaskID
	read := taskread.Reader{Store: reader, Queue: r.Queue(root), Catalog: r.Catalog, Registry: r.Registry(), Environment: r.Environment}
	value, observation, err := read.Read(ctx, request)
	if value.Version != 0 {
		response.TaskRead = &value
	}
	response.TaskObservation = observation
	applyCurrent(&response, observation)
	if err != nil {
		return nativeview.Failure(response, err)
	}
	return response, 0, nil
}

func applyCurrent(response *controlresponse.Envelope, observed *currentview.CurrentTaskObservation) {
	if observed == nil {
		return
	}
	response.Admission, response.Liveness, response.Publication = observed.Admission, observed.Liveness, observed.Publication
	response.Status, response.Outcome, response.EvidenceSHA256 = observed.Status, observed.Outcome, observed.EvidenceSHA256
}
