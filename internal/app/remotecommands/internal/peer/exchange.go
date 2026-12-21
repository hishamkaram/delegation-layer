package peer

import (
	"context"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	connretry "github.com/hishamkaram/delegation-layer/internal/remote/connection"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	remotewire "github.com/hishamkaram/delegation-layer/internal/remote/wire"
	"github.com/hishamkaram/delegation-layer/internal/sshconfig"
	"github.com/hishamkaram/delegation-layer/internal/sshtransport"
)

type sshExchange struct {
	connection sshconfig.Connection
	options    sshtransport.Options
}

func New(connection sshconfig.Connection, options sshtransport.Options) remote.Coordinator {
	return remote.Coordinator{Exchange: sshExchange{connection: connection, options: options}}
}

func (e sshExchange) Call(ctx context.Context, request remoteprotocol.Request) (response remoteprotocol.Response, resultErr error) {
	client, err := sshtransport.Dial(ctx, e.connection, e.options)
	if err != nil {
		return response, &connretry.BeforeSendError{Err: err}
	}
	defer func() { mergeRemoteConnectionClose(&resultErr, client.Close()) }()
	channel, err := client.Open(ctx)
	if err != nil {
		return response, &connretry.BeforeSendError{Err: err}
	}
	defer func() { mergeRemoteConnectionClose(&resultErr, channel.Close()) }()
	frame := remotewire.Framer{Reader: channel, Writer: channel}
	if err = frame.WriteRequest(request); err != nil {
		return response, err
	}
	if response, err = frame.ReadResponse(); err != nil {
		return response, err
	}
	for _, d := range client.Diagnostics() {
		diagnostic := d.Code
		if d.Count > 0 {
			diagnostic = fmt.Sprintf("%s:%d", d.Code, d.Count)
		}
		response.Diagnostics = append(response.Diagnostics, diagnostic)
	}
	response.Identity.Host = e.connection.HostName
	response.Identity.Port = e.connection.Port
	response.Identity.User = e.connection.User
	response.Identity.HostKey = client.Fingerprint()
	return response, nil
}

func mergeRemoteConnectionClose(primary *error, cleanup error) {
	if cleanup == nil {
		return
	}
	if *primary == nil {
		*primary = &connretry.VerifiedResponseError{Err: cleanup}
		return
	}
	var received *connretry.VerifiedResponseError
	if errors.As(*primary, &received) {
		*primary = &connretry.VerifiedResponseError{Err: errors.Join(received.Err, cleanup)}
		return
	}
	*primary = errors.Join(*primary, cleanup)
}
