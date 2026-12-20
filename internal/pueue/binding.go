package pueue

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/commandclass"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configidentity"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationref"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/installedpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/savedresolution"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/versionprobe"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func (c *Client) readBinding() (supervisorref.SupervisorRef, error) {
	binding, err := configidentity.Read(c.runtimeBinding, c.resolution)
	if err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	return installedpath.BindClient(binding)
}

func (c *Client) verify(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := c.verifyBinding(); err != nil {
		return err
	}
	return ctx.Err()
}

func (c *Client) verifyBinding() error {
	comparison, err := c.compareBinding()
	if err != nil {
		return err
	}
	if comparison != generationref.Equal {
		return protocol.ErrBinding
	}
	return nil
}

// runtimeConfigAuthenticated reports whether the runtime config still has the
// exact config identity bound at runtime. It reads no executable, so an owner
// that needs only the bound config, such as stale endpoint removal for a
// predecessor whose client was removed, can authenticate it.
func (c *Client) runtimeConfigAuthenticated() (bool, error) {
	current, err := configidentity.Read(c.runtimeBinding, c.resolution)
	if err != nil {
		return false, prooferr.Classify(protocol.ErrBinding, err)
	}
	return current == c.runtimeBinding, nil
}

// compareBinding reads the canonical binding once. Every read, parse,
// resolution, symlink or executable fault returns the zero comparison.
func (c *Client) compareBinding() (generationref.Comparison, error) {
	current, err := c.readBinding()
	if err != nil {
		return 0, prooferr.Classify(protocol.ErrBinding, err)
	}
	return generationref.Compare(current, c.runtimeBinding), nil
}

func (c *Client) checkVersion(ctx context.Context) (string, error) {
	result, err := c.command(ctx, nil, "--version")
	if err != nil {
		if commandclass.CallerInterrupted(ctx, err) {
			return "", err
		}
		return "", versionprobe.BindingError(err)
	}
	return versionprobe.Validate(result)
}

func (c *Client) resolution() (pathcontext.Context, error) {
	return pathcontext.Resolve(controlenv.ForCommand(c.options.Environment), c.options.Resolution, c.options.resolutionPinned)
}

func privateResolution(options Options) (pathcontext.Context, error) {
	return savedresolution.Private(options.Resolution, options.resolutionPinned, options.Environment)
}
