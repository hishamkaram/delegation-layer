package connect

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/authorization"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/access"
	gatewayoptions "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/currentexec"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/foreground"
	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/rootcontext"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/selectedprofile"
)

func Run(ctx context.Context, args input.Arguments, root, profile string, deps gatewayoptions.Dependencies, diagnostic io.Writer, response gatewayreply.Response) (gatewayreply.Response, error) {
	auth, cancel := context.WithTimeout(ctx, 10*time.Minute)
	response, err := enroll(auth, args, root, profile, deps, diagnostic, response)
	cancel()
	if err != nil {
		return response, err
	}
	if args.Foreground {
		return foreground.Serve(ctx, deps.Selected(profile), response)
	}
	if deps.RegisterProfile != nil {
		if err = deps.RegisterProfile(ctx, root, profile); err != nil {
			return response, err
		}
	}
	return deps.ServiceSelection(profile).InstallAndStart(ctx, response)
}

func enroll(ctx context.Context, args input.Arguments, root, profile string, deps gatewayoptions.Dependencies, diagnostic io.Writer, response gatewayreply.Response) (gatewayreply.Response, error) {
	accessMode, err := access.ConnectMode(ctx, deps.Selected(profile), args)
	if err != nil {
		return response, err
	}
	root, observed, err := rootcontext.Inspect(ctx, root, deps.Predicates, true, accessMode == deviceclient.AccessUnrestricted)
	if err != nil {
		return response, err
	}
	if checkErr := selectedprofile.CheckStart(root); checkErr != nil {
		return response, checkErr
	}
	executable, err := currentexec.Resolve(deps.Executable)
	if err != nil {
		return response, err
	}
	name := args.DeviceName
	if name == "" {
		name, err = os.Hostname()
		if err != nil {
			return response, err
		}
	}
	options := deviceclient.ConnectOptions{GatewayURL: args.GatewayURL, ProfileDirectory: profile, DelegateExecutable: executable, DelegateRoot: root, DelegateRootContext: observed.RootToken, DeviceName: name, ReplaceExisting: args.Replace, PresentChallenge: authorization.Present(diagnostic, executable, args.Headless, deps.Environment, deps.OpenBrowser)}
	options.AccessMode = deviceclient.AccessMode(args.AccessMode)
	if args.PrivateCA != "" {
		options.PrivateCAFile, err = filepath.Abs(args.PrivateCA)
		if err != nil {
			return response, err
		}
	}
	if args.TokenFile == "-" {
		options.EnrollmentTokenReader = deps.Input
	} else if args.TokenFile != "" {
		options.EnrollmentTokenFile, err = filepath.Abs(args.TokenFile)
		if err != nil {
			return response, err
		}
	}
	status, err := deps.Client.Connect(ctx, options)
	response.Credential = &status
	return response, err
}
