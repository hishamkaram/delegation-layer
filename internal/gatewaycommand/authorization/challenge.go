package authorization

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/browser"
)

func Present(diagnostic io.Writer, executable string, headless bool, environment []string, openBrowser func(context.Context, string) error) func(context.Context, deviceclient.Challenge) error {
	return func(ctx context.Context, challenge deviceclient.Challenge) error {
		if _, err := fmt.Fprintf(diagnostic, "Authorize this device at %s\nUser code: %s\n", challenge.VerificationURI, challenge.UserCode); err != nil {
			return err
		}
		if headless {
			return nil
		}
		opener := openBrowser
		if opener == nil {
			opener = func(ctx context.Context, uri string) error {
				return browser.Open(ctx, executable, environment, uri)
			}
		}
		openCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := opener(openCtx, challenge.VerificationURI); err != nil {
			_, writeErr := io.WriteString(diagnostic, "Browser activation was not confirmed; open the URL above in a browser and enter the same code.\n")
			return writeErr
		}
		return nil
	}
}
