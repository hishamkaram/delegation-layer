package control

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	hostproc "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/process"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	hostjournal "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/journal"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/maintenance"
	hostwire "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/wire"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
)

func Contact(ctx context.Context, epoch hostjournal.Epoch, action string) (hostwire.Response, error) {
	return contact(ctx, epoch, action, "")
}

func Return(ctx context.Context, epoch hostjournal.Epoch, operation string) (hostwire.Response, error) {
	if operation == "" {
		return hostwire.Response{}, protocol.ErrIdentity
	}
	return contact(ctx, epoch, hostwire.ReturnAction, operation)
}

func contact(ctx context.Context, epoch hostjournal.Epoch, action, operation string) (hostwire.Response, error) {
	response, err := exchange[hostwire.Response](ctx, epoch, action, operation)
	if err == nil {
		err = ValidateResponse(response.Status, epoch)
	}
	if err == nil && response.Code != "" {
		err = ResponseError(response.Code)
	}
	return response, err
}

func Exchange[T hostwire.Reply](ctx context.Context, epoch hostjournal.Epoch, action string) (T, error) {
	return exchange[T](ctx, epoch, action, "")
}

func exchange[T hostwire.Reply](ctx context.Context, epoch hostjournal.Epoch, action, operation string) (response T, resultErr error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", epoch.Endpoint)
	if err != nil {
		return response, err
	}
	defer func() { resultErr = errors.Join(resultErr, conn.Close()) }()
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return response, protocol.ErrIdentity
	}
	if err = authenticateHost(unixConn, epoch); err != nil {
		return response, err
	}
	deadline := time.Now().Add(5 * time.Second)
	if callerDeadline, bounded := ctx.Deadline(); bounded {
		deadline = callerDeadline
	}
	if err = conn.SetDeadline(deadline); err != nil {
		return response, err
	}
	// The owned cancellation watcher is joined before the connection closes.
	finished, watchDone := Watch(ctx, conn)
	defer func() { close(finished); resultErr = errors.Join(resultErr, <-watchDone) }()
	client, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		return response, err
	}
	request := hostwire.Request{Protocol: protocol.ProtocolVersion, RootID: epoch.RootID, Epoch: epoch.Epoch, Host: epoch.Host, Client: hostproc.Identity(client), BuildID: epoch.BuildID, Action: action, Operation: operation}
	if err = hostwire.Write(conn, request); err != nil {
		return response, errors.Join(err, ctx.Err())
	}
	var candidate T
	if err = hostwire.Read(bufio.NewReader(conn), &candidate); err != nil {
		return response, errors.Join(err, ctx.Err())
	}
	return candidate, nil
}

func AuthenticateRequest(conn *net.UnixConn, epoch hostjournal.Epoch, request hostwire.Request) error {
	peer, uid, err := connectionPeer(conn)
	if err != nil || uid != epoch.UID {
		return errors.Join(protocol.ErrIdentity, err)
	}
	if request.Protocol != protocol.ProtocolVersion || request.RootID != epoch.RootID || request.Epoch != epoch.Epoch || request.Host != epoch.Host || request.Client.PID != peer {
		return protocol.ErrIdentity
	}
	if (request.Action == hostwire.ReturnAction) != (request.Operation != "") {
		return protocol.ErrIdentity
	}
	present, err := hostproc.Present(request.Client)
	if err != nil || !present {
		return errors.Join(protocol.ErrIdentity, err)
	}
	return nil
}

func authenticateHost(conn *net.UnixConn, epoch hostjournal.Epoch) error {
	peer, uid, err := connectionPeer(conn)
	if err != nil || uid != os.Geteuid() || peer != epoch.Host.PID {
		return errors.Join(protocol.ErrIdentity, err)
	}
	present, err := hostproc.Present(epoch.Host)
	if err != nil || !present {
		return errors.Join(protocol.ErrIdentity, err)
	}
	return nil
}

func ValidateResponse(status hostwire.Status, epoch hostjournal.Epoch) error {
	if status.Epoch != epoch.Epoch || status.Host != epoch.Host || status.BuildID != epoch.BuildID || status.Protocol != epoch.Protocol {
		return protocol.ErrIdentity
	}
	return nil
}

func Watch(ctx context.Context, conn net.Conn) (chan struct{}, <-chan error) {
	finished := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		select {
		case <-ctx.Done():
			done <- conn.SetDeadline(time.Now())
		case <-finished:
			done <- nil
		}
	}()
	return finished, done
}

func ResponseError(code string) error {
	switch code {
	case "incompatible":
		return protocol.ErrIncompatible
	case "identity":
		return protocol.ErrIdentity
	case hostretention.PolicyWriteUnconfirmed:
		return maintenance.WriteFailure(nil)
	default:
		return fmt.Errorf("scheduler host control failed: %s", code)
	}
}
