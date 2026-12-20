package configpath

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	protocolconfig "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/config"
	"github.com/hishamkaram/delegation-layer/internal/pueue/socketpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/terminalcallback"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

type Resolved struct {
	Client            protocolconfig.ClientConfig
	Daemon            protocolconfig.DaemonConfig
	PueueDirectory    string
	RuntimeDirectory  string
	AliasFile         string
	SocketPath        string
	PIDPath           string
	SecretPath        string
	CertificatePath   string
	KeyPath           string
	SocketPermissions *uint32
	Host              string
	Port              string
}

// Resolve is pure. Relative filesystem coordinates are rejected because
// an existing daemon's cwd cannot be inferred from a client config file.
func Resolve(c *protocolconfig.Config, r pathcontext.Context) (Resolved, error) {
	if c == nil || (r.OS != "darwin" && r.OS != "linux") {
		return Resolved{}, protocol.ErrConfiguration
	}
	if !c.Shared.UseUnixSocket {
		return Resolved{}, fmt.Errorf("%w: only Unix socket endpoints are supported", protocol.ErrConfiguration)
	}
	if err := pathcontext.Validate(r); err != nil {
		return Resolved{}, err
	}
	dataFallback := "./pueue"
	if r.DataLocalDirectory != "" {
		dataFallback = filepath.Join(r.DataLocalDirectory, "pueue")
	}
	data, err := resolvePath(c.Shared.PueueDirectory, dataFallback, r.Home)
	if err != nil {
		return Resolved{}, err
	}
	runtimeDir, err := resolvePath(c.Shared.RuntimeDirectory, valueOrNonempty(r.RuntimeDirectory, data), r.Home)
	if err != nil {
		return Resolved{}, err
	}
	return resolveRemaining(c, r, data, runtimeDir)
}

func valueOrNonempty(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func resolvePath(explicit *string, fallback, home string) (string, error) {
	p := protocolconfig.ValueOr(explicit, fallback)
	if p == "~" || strings.HasPrefix(p, "~/") {
		if !filepath.IsAbs(home) {
			return "", fmt.Errorf("%w: home required for tilde expansion", protocol.ErrConfiguration)
		}
		p = filepath.Join(home, strings.TrimPrefix(p, "~/"))
		if protocolconfig.ValueOr(explicit, fallback) == "~" {
			p = home
		}
	}
	if !filepath.IsAbs(p) || strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("%w: explicit absolute resolved paths required", protocol.ErrConfiguration)
	}
	return filepath.Clean(p), nil
}

func resolveRemaining(c *protocolconfig.Config, r pathcontext.Context, data, runtimeDir string) (Resolved, error) {
	if c.Shared.UnixSocketPath == nil && (r.Username == "" || strings.ContainsAny(r.Username, "/\\\x00")) {
		return Resolved{}, fmt.Errorf("%w: valid username required for default socket", protocol.ErrConfiguration)
	}
	aliasFallback := "pueue_aliases.yml"
	if r.ConfigDirectory != "" {
		aliasFallback = filepath.Join(r.ConfigDirectory, "pueue", "pueue_aliases.yml")
	}
	result := Resolved{Client: c.Client, Daemon: c.Daemon, PueueDirectory: data, RuntimeDirectory: runtimeDir, SocketPermissions: c.Shared.UnixSocketPermissions, Host: c.Shared.Host, Port: c.Shared.Port}
	paths := []struct {
		target   *string
		explicit *string
		fallback string
	}{
		{&result.SocketPath, c.Shared.UnixSocketPath, filepath.Join(runtimeDir, "pueue_"+r.Username+".socket")},
		{&result.AliasFile, c.Shared.AliasFile, aliasFallback},
		{&result.PIDPath, c.Shared.PIDPath, filepath.Join(runtimeDir, "pueue.pid")},
		{&result.SecretPath, c.Shared.SharedSecretPath, filepath.Join(data, "shared_secret")},
		{&result.CertificatePath, c.Shared.DaemonCert, filepath.Join(data, "certs", "daemon.cert")},
		{&result.KeyPath, c.Shared.DaemonKey, filepath.Join(data, "certs", "daemon.key")},
	}
	for _, p := range paths {
		v, err := resolvePath(p.explicit, p.fallback, r.Home)
		if err != nil {
			return Resolved{}, err
		}
		*p.target = v
	}
	if err := socketpath.ValidateBytes(r.OS, len(result.SocketPath)); err != nil {
		return Resolved{}, err
	}
	return result, nil
}

func (r Resolved) Endpoint() string { return "unix:" + r.SocketPath }

// Digest binds effective configuration, excluding irrelevant process environment.
func (r Resolved) Digest() (string, error) {
	data, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	return taskdigest.ComputeSHA256(data), nil
}

// ValidateIsolation is a preflight for the private real-daemon acceptance owner.
// It performs no creation and refuses symlink traversal through existing parents.
func (r Resolved) ValidateIsolation(base string) error {
	if !filepath.IsAbs(base) || filepath.Clean(base) != base {
		return protocol.ErrConfiguration
	}
	paths := []string{r.PueueDirectory, r.RuntimeDirectory, r.AliasFile, r.SocketPath, r.PIDPath, r.SecretPath, r.CertificatePath, r.KeyPath}
	for _, path := range paths {
		rel, err := filepath.Rel(base, path)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("%w: private path escapes base", protocol.ErrConfiguration)
		}
		if err := privatepath.RejectSymlinks(path); err != nil {
			return err
		}
	}
	if r.Client.ShowConfirmationQuestions || len(r.Daemon.EnvVars) != 0 {
		return fmt.Errorf("%w: private fixture must disable confirmation and environment overrides", protocol.ErrConfiguration)
	}
	if r.Daemon.Callback != nil && !terminalcallback.Configured(base, r.Daemon.Callback) {
		return fmt.Errorf("%w: private fixture callback differs from Delegate terminal event contract", protocol.ErrConfiguration)
	}
	if r.Daemon.ShellCommand == nil || !slices.Equal(*r.Daemon.ShellCommand, []string{"/bin/sh", "-c", "{{ pueue_command_string }}"}) {
		return fmt.Errorf("%w: private fixture requires pinned shell command", protocol.ErrConfiguration)
	}
	return nil
}

func Private(data []byte, base string, resolution pathcontext.Context) (Resolved, error) {
	config, err := protocolconfig.ParseConfig(data)
	if err != nil {
		return Resolved{}, err
	}
	resolved, err := Resolve(config, resolution)
	if err != nil {
		return Resolved{}, err
	}
	if err = resolved.ValidateIsolation(base); err != nil {
		return Resolved{}, err
	}
	return resolved, nil
}
