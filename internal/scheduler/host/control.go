package host

import (
	"bufio"
	"context"
	"errors"
	"net"
	"time"

	hostcontrol "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/control"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/installation"
	hostjournal "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/journal"
	hostwire "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/wire"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
)

type controlResponse struct {
	hostwire.Response
	health    *installation.Health
	retention *hostretention.Status
}

type controlRequest struct {
	request hostwire.Request
	reply   chan controlResponse
	served  <-chan error
}

// Requests carry exact generation/process bindings. A handler never mutates
// intent; the H-owning loop alone publishes before acknowledging a stop.
func serveConnection(ctx context.Context, conn *net.UnixConn, epoch hostjournal.Epoch, requests chan<- controlRequest) (resultErr error) {
	var served chan error
	defer func() {
		resultErr = errors.Join(resultErr, conn.Close())
		if served != nil {
			served <- resultErr
		}
	}()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	finished, watchDone := hostcontrol.Watch(ctx, conn)
	defer func() { close(finished); resultErr = errors.Join(resultErr, <-watchDone) }()
	var request hostwire.Request
	if err := hostwire.Read(bufio.NewReader(conn), &request); err != nil {
		return err
	}
	if err := hostcontrol.AuthenticateRequest(conn, epoch, request); err != nil {
		return err
	}
	reply := make(chan controlResponse, 1)
	served = make(chan error, 1)
	select {
	case requests <- controlRequest{request: request, reply: reply, served: served}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case response := <-reply:
		switch request.Action {
		case "health":
			return hostwire.Write(conn, hostwire.HealthResponse{Status: response.Status, Accepted: response.Accepted, Code: response.Code, Health: response.health})
		case "retention":
			return hostwire.Write(conn, response.legacyRetention())
		case hostwire.RetentionV2Action:
			retention := hostwire.RetentionV2Response{Status: response.Status, Accepted: response.Accepted, Code: response.Code}
			if response.retention != nil {
				retention.Report = hostwire.EncodeObservation(*response.retention)
			}
			return hostwire.Write(conn, retention)
		}
		return hostwire.Write(conn, response.Response)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (response controlResponse) legacyRetention() hostwire.RetentionResponse {
	reply := hostwire.RetentionResponse{Status: response.Status, Accepted: response.Accepted, Code: response.Code}
	if response.retention != nil && response.retention.State == hostretention.Unknown {
		// A v1 reader cannot represent a policy with no trusted age.
		reply.Code = "retention_unavailable"
	} else if response.retention != nil {
		reply.Retention = hostwire.EncodeRetention(*response.retention)
	}
	return reply
}
