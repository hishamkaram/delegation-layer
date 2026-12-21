package discovery

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/config"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
)

// Native default discovery visits CWD through the nearest .git marker. A
// directory marker requires HEAD. System/managed settings cannot override the
// default markers in this profile; user configuration is disabled in argv.
func PolicyFiles(workspace string) ([]string, error) {
	root, err := projectRoot(workspace)
	if err != nil {
		return nil, err
	}
	system, err := config.CanonicalizePath("/etc/codex")
	if err != nil {
		return nil, err
	}
	paths := []string{filepath.Join(system, "config.toml"), filepath.Join(system, "requirements.toml"), filepath.Join(system, "managed_config.toml")}
	for directory := workspace; ; directory = filepath.Dir(directory) {
		paths = append(paths, filepath.Join(directory, ".codex", "config.toml"))
		if len(paths) >= effectivepolicy.MaxPolicySources-3 {
			return nil, fmt.Errorf("%w: policy inventory exceeds the source bound", cxcontract.ErrUnsupportedProfile)
		}
		if directory == root {
			break
		}
	}
	return paths, nil
}

func projectRoot(workspace string) (string, error) {
	for directory := workspace; ; directory = filepath.Dir(directory) {
		valid, err := gitRootMarker(filepath.Join(directory, ".git"))
		if err != nil {
			return "", err
		}
		if valid {
			return directory, nil
		}
		if filepath.Dir(directory) == directory {
			break
		}
	}
	return "", fmt.Errorf("%w: a Git workspace is required", cxcontract.ErrUnsupportedProfile)
}

func gitRootMarker(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%w: inspect Git marker: %w", cxcontract.ErrUnsupportedProfile, err)
	}
	if info.Mode().IsRegular() {
		return true, nil
	}
	if !info.IsDir() {
		return false, fmt.Errorf("%w: unsupported Git marker type", cxcontract.ErrUnsupportedProfile)
	}
	head, err := os.Lstat(filepath.Join(path, "HEAD"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%w: inspect Git HEAD: %w", cxcontract.ErrUnsupportedProfile, err)
	}
	if !head.Mode().IsRegular() {
		return false, fmt.Errorf("%w: unsupported Git HEAD type", cxcontract.ErrUnsupportedProfile)
	}
	return true, nil
}
