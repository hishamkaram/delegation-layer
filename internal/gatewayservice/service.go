// Package gatewayservice manages only the current user's Gateway connector
// service. Native task admission, processes and outcomes have separate owners.
package gatewayservice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/guijournal"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/invocation"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/privatemode"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/profilelock"

	"github.com/hishamkaram/delegation-layer/internal/config"
	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

// Result describes joined command completion. Nonzero ExitCode is distinct
// from command transport, cancellation, cleanup or output-limit errors.
type Result struct {
	Stdout   []byte
	ExitCode int
}

// Runner executes exactly the selected installed executable and argv, with a
// finite caller deadline and joined process cleanup. Run captures bounded output;
// Probe discards output and reports only a proven exit code.
type Runner interface {
	Run(context.Context, string, []string) (Result, error)
	Probe(context.Context, string, []string) (int, error)
}

// Config is selected by the thin Native caller. Directory is the canonical
// user service-manager directory. Only Path is persisted from the environment.
// RuntimeInactive borrows the profile owner's identity lease and releases it;
// it must never infer absence from a stale PID or inspect Native task records.
type Config struct {
	Platform          servicedef.Platform
	ProfileDirectory  string
	Executable        string
	Directory         string
	ManagerExecutable string
	UID               int
	Path              string
	Runner            Runner
	RuntimeInactive   func(context.Context) (bool, error)
}

// Manager holds immutable installation choices. The profile directory inode
// serializes operations across processes; the service file is installation
// authority, and the OS manager owns connector process registration.
type Manager struct {
	slot     invocation.Slot
	config   Config
	profile  os.FileInfo
	name     string
	filename string
	rendered []byte
	// Per-manager durability boundary; production uses Native's platform barrier.
	directoryBarrier func(*os.File) error
}

func New(c Config) (*Manager, error) {
	if err := validateInstallation(c); err != nil {
		return nil, err
	}
	profile, err := os.Lstat(c.ProfileDirectory)
	if err != nil {
		return nil, errors.Join(servicedef.ErrConfiguration, err)
	}
	if err = privatemode.Directory(profile, c.UID, true); err != nil {
		return nil, errors.Join(servicedef.ErrConfiguration, err)
	}
	digest := sha256.Sum256([]byte(c.ProfileDirectory))
	name := "delegate-gateway-" + hex.EncodeToString(digest[:])
	suffix := ".service"
	if c.Platform == servicedef.MacOS {
		name, suffix = "delegate.gateway."+hex.EncodeToString(digest[:]), ".plist"
	}
	m := &Manager{slot: invocation.New(c.ProfileDirectory, guijournal.Barrier), config: c, profile: profile, name: name, filename: name + suffix, directoryBarrier: diskbarrier.BarrierFile}
	if servicedef.ValidPath(c.Path) {
		m.rendered, err = servicedef.Render(c.definition(), name)
		if len(m.rendered) > servicedef.MaxBytes {
			return nil, servicedef.ErrConfiguration
		}
	}
	return m, err
}

func (c Config) definition() servicedef.Spec {
	return servicedef.Spec{Platform: c.Platform, Executable: c.Executable, ProfileDirectory: c.ProfileDirectory, Path: c.Path}
}

func validateInstallation(c Config) error {
	if c.Runner == nil || c.RuntimeInactive == nil || c.UID != os.Getuid() || (c.Platform != servicedef.Linux && c.Platform != servicedef.MacOS) {
		return servicedef.ErrConfiguration
	}
	// The saved executable is inert service-definition identity during cleanup.
	// Removal or replacement must not prevent stopping its exact managed unit.
	if !filepath.IsAbs(c.Executable) || filepath.Clean(c.Executable) != c.Executable || !servicedef.ValidText(c.Executable) {
		return servicedef.ErrConfiguration
	}
	for _, path := range []string{c.ProfileDirectory, c.Directory, c.ManagerExecutable} {
		canonical, err := config.CanonicalizePath(path)
		if err != nil || canonical != path || !servicedef.ValidText(path) {
			return errors.Join(servicedef.ErrConfiguration, err)
		}
	}
	if _, err := verifiedexec.LocatePath(c.ManagerExecutable); err != nil {
		return errors.Join(servicedef.ErrConfiguration, err)
	}
	return nil
}

func (m *Manager) requireSourceExecutable() error {
	selected, err := verifiedexec.LocatePath(m.config.Executable)
	if err != nil || selected != m.config.Executable {
		return errors.Join(servicedef.ErrConfiguration, err)
	}
	return nil
}

// WithProfileLock serializes a Native serve startup decision with service
// operations. The callback retains its own runtime identity lease before it
// returns; this coordination lock must not span the connector's lifetime.
func (m *Manager) WithProfileLock(ctx context.Context, action func() error) error {
	return profilelock.WithIdentity(ctx, m.config.ProfileDirectory, m.profile, action)
}
