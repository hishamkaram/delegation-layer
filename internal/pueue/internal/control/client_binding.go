package control

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"golang.org/x/sys/unix"
)

func (c *Client) readBinding() (task.SupervisorRef, error) {
	binding, err := c.readConfigBinding()
	if err != nil {
		return task.SupervisorRef{}, err
	}
	executable, err := canonicalExecutable(binding.ClientExecutable)
	if err != nil || executable != binding.ClientExecutable {
		return task.SupervisorRef{}, errors.Join(ErrBinding, err)
	}
	binding.ExecutableIdentity = task.ExecutableIdentityInstalledPathV1
	binding.ClientSHA256, binding.DaemonSHA256 = "", ""
	return binding, nil
}

// readConfigBinding derives the config identity of the runtime binding from
// the current config bytes and their resolution: config digest, endpoint,
// resolved config digest and any recorded resolution. Executable fields are
// copied from the runtime binding; readBinding validates selected installed
// executable metadata without reading its contents.
func (c *Client) readConfigBinding() (task.SupervisorRef, error) {
	runtimeBinding := c.runtimeBinding
	if err := rejectSymlinkComponents(runtimeBinding.ConfigPath); err != nil {
		return task.SupervisorRef{}, err
	}
	data, err := readRegular(runtimeBinding.ConfigPath, MaxControlBytes)
	if err != nil {
		return task.SupervisorRef{}, fmt.Errorf("%w: read explicit config: %w", ErrConfiguration, err)
	}
	config, err := ParseConfig(data)
	if err != nil {
		return task.SupervisorRef{}, err
	}
	resolution, err := c.resolution()
	if err != nil {
		return task.SupervisorRef{}, err
	}
	resolved, err := ResolveConfig(config, resolution)
	if err != nil {
		return task.SupervisorRef{}, err
	}
	fingerprint, err := resolved.Digest()
	if err != nil {
		return task.SupervisorRef{}, err
	}
	binding := task.SupervisorRef{ExecutableIdentity: runtimeBinding.ExecutableIdentity, ClientExecutable: runtimeBinding.ClientExecutable, ClientSHA256: runtimeBinding.ClientSHA256, DaemonExecutable: runtimeBinding.DaemonExecutable, DaemonSHA256: runtimeBinding.DaemonSHA256, ResolutionCwd: runtimeBinding.ResolutionCwd, ConfigPath: runtimeBinding.ConfigPath, ConfigDigest: task.ComputeSHA256(data), Endpoint: resolved.Endpoint(), ResolvedConfigSHA256: fingerprint, ObservedVersion: runtimeBinding.ObservedVersion}
	if runtimeBinding.Endpoint == "" || runtimeBinding.ResolutionOS != "" {
		setBindingResolution(&binding, resolution)
	}
	return binding, nil
}

func readRegular(path string, limit int64) (data []byte, err error) {
	f, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	return task.ReadBounded(f, limit)
}

func openRegular(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("%w: open regular file: %w", ErrConfiguration, err)
	}
	f := os.NewFile(uintptr(fd), path)
	if f == nil {
		return nil, errors.Join(ErrConfiguration, unix.Close(fd))
	}
	info, err := f.Stat()
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	if !info.Mode().IsRegular() {
		return nil, errors.Join(ErrConfiguration, f.Close())
	}
	return f, nil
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
	if comparison != bindingEqual {
		return ErrBinding
	}
	return nil
}

// bindingComparison is the result of one successful comparison of the
// canonical config binding with the runtime binding.
type bindingComparison uint8

const (
	bindingEqual bindingComparison = iota + 1
	// bindingConfigChanged differs only in the identity readBinding derives
	// from the config bytes and their resolution: config digest, endpoint and
	// resolved config digest. Path, executables, resolution and version match.
	bindingConfigChanged
	bindingChanged
)

// runtimeConfigAuthenticated reports whether the runtime config still has the
// exact config identity bound at runtime. It reads no executable, so an owner
// that needs only the bound config, such as stale endpoint removal for a
// predecessor whose client was removed, can authenticate it.
func (c *Client) runtimeConfigAuthenticated() (bool, error) {
	current, err := c.readConfigBinding()
	if err != nil {
		return false, errors.Join(ErrBinding, err)
	}
	return current == c.runtimeBinding, nil
}

// compareBinding reads the canonical binding once. Every read, parse,
// resolution, symlink or executable fault returns the zero comparison.
func (c *Client) compareBinding() (bindingComparison, error) {
	current, err := c.readBinding()
	if err != nil {
		return 0, errors.Join(ErrBinding, err)
	}
	current.ObservedVersion = c.runtimeBinding.ObservedVersion
	if current == c.runtimeBinding {
		return bindingEqual, nil
	}
	configOnly := c.runtimeBinding
	configOnly.ConfigDigest, configOnly.Endpoint, configOnly.ResolvedConfigSHA256 = current.ConfigDigest, current.Endpoint, current.ResolvedConfigSHA256
	if configOnly == current {
		return bindingConfigChanged, nil
	}
	return bindingChanged, nil
}

func (c *Client) checkVersion(ctx context.Context) (string, error) {
	result, err := c.command(ctx, nil, "--version")
	if err != nil {
		if callerInterruption(ctx, err) {
			return "", err
		}
		return "", bindingProbeError(err)
	}
	return validateVersionResult(result)
}

// callerInterruption reports whether err records only that the caller's own
// context ended before the operation produced a result. Such an operation
// never ran against the supervisor, so it is evidence of neither binding drift
// nor unknown queue state. A pure context error while ctx is still live came
// from somewhere else and keeps its caller's fault attribution.
func callerInterruption(ctx context.Context, err error) bool {
	return ctx.Err() != nil && task.ContextInterruptionOnly(err)
}

// An unfinished probe has no result that can establish binding drift. Retain
// its command owner and any independently established failure unchanged.
func bindingProbeError(err error) error {
	if err == nil || pendingFrom(err) != nil {
		return err
	}
	return errors.Join(ErrBinding, err)
}

func validateVersionResult(result CommandResult) (string, error) {
	if result.Err != nil {
		return "", errors.Join(ErrBinding, result.Err)
	}
	if len(result.Stdout) == 0 || len(result.Stdout) > MaxControlBytes || !utf8.Valid(result.Stdout) {
		return "", fmt.Errorf("%w: supervisor did not report a usable version", ErrBinding)
	}
	version := strings.TrimSpace(string(result.Stdout))
	if version == "" {
		return "", fmt.Errorf("%w: supervisor did not report a usable version", ErrBinding)
	}
	for _, character := range version {
		if unicode.IsControl(character) {
			return "", fmt.Errorf("%w: supervisor did not report a usable version", ErrBinding)
		}
	}
	return version, nil
}
