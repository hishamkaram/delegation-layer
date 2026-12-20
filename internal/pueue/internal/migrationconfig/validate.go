package migrationconfig

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/pueue/configpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func Validate(resolved configpath.Resolved, base, endpoint string) error {
	if err := resolved.ValidateIsolation(base); err != nil {
		return err
	}
	want := map[string]string{
		"pueue data":  filepath.Join(base, "data"),
		"runtime":     filepath.Join(base, "run"),
		"alias":       filepath.Join(base, "aliases.yml"),
		"pid":         filepath.Join(base, "run", "pueue.pid"),
		"secret":      filepath.Join(base, "data", "shared_secret"),
		"certificate": filepath.Join(base, "data", "certs", "daemon.cert"),
		"key":         filepath.Join(base, "data", "certs", "daemon.key"),
	}
	actual := map[string]string{
		"pueue data":  resolved.PueueDirectory,
		"runtime":     resolved.RuntimeDirectory,
		"alias":       resolved.AliasFile,
		"socket":      resolved.SocketPath,
		"pid":         resolved.PIDPath,
		"secret":      resolved.SecretPath,
		"certificate": resolved.CertificatePath,
		"key":         resolved.KeyPath,
	}
	for name, expected := range want {
		if actual[name] != expected {
			return fmt.Errorf("%w: legacy private supervisor %s path changed", protocol.ErrBinding, name)
		}
	}
	if endpoint != "" {
		socketPath, err := SocketPath(endpoint)
		if err != nil {
			return err
		}
		if resolved.SocketPath != socketPath {
			return fmt.Errorf("%w: legacy private supervisor socket path changed", protocol.ErrBinding)
		}
	} else if err := privatepath.Within(base, resolved.SocketPath); err != nil {
		return fmt.Errorf("%w: legacy private supervisor endpoint is outside its private directory", protocol.ErrBinding)
	}
	if resolved.Host != "127.0.0.1" || resolved.Port != "6924" || resolved.SocketPermissions == nil || *resolved.SocketPermissions != 448 {
		return fmt.Errorf("%w: legacy private supervisor transport settings changed", protocol.ErrBinding)
	}
	return nil
}

func SocketPath(endpoint string) (string, error) {
	const prefix = "unix:"
	if !strings.HasPrefix(endpoint, prefix) {
		return "", fmt.Errorf("%w: saved supervisor endpoint is not a Unix socket", protocol.ErrBinding)
	}
	path := strings.TrimPrefix(endpoint, prefix)
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsRune(path, 0) {
		return "", fmt.Errorf("%w: saved supervisor endpoint is invalid", protocol.ErrBinding)
	}
	if err := privatepath.RejectSymlinks(path); err != nil {
		return "", err
	}
	return path, nil
}
