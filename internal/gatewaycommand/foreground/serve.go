package foreground

import (
	"context"
	"errors"
	"time"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/selectedprofile"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/sdk"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/profilelock"
)

func Serve(ctx context.Context, c selectedprofile.Profile, response gatewayreply.Response) (gatewayreply.Response, error) {
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err := c.Inspect(startup); err != nil {
		return response, err
	}
	var runtime sdk.Runtime
	err := profilelock.WithProfileLock(startup, c.Directory, func() error {
		var openErr error
		runtime, openErr = c.Client.OpenRuntime(startup, c.Directory)
		return openErr
	})
	if err != nil {
		if runtime != nil {
			err = errors.Join(err, runtime.Close())
		}
		return response, err
	}
	cancel()
	serveErr := runtime.Serve(ctx)
	closeErr := runtime.Close()
	if deviceclient.IsExpectedShutdown(serveErr, closeErr) {
		return response, nil
	}
	return response, errors.Join(serveErr, closeErr)
}
