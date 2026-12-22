// Package probe detects newer distributions on an installation's recorded
// package channel. It never launches a process or changes the installation.
package probe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/release"
)

// Check returns the exact activation argv or nil if no newer package exists.
// Only the package entrypoint captured by activation may initiate the change.
func Check(ctx context.Context, i activation.Installation) ([]string, error) {
	update, err := Detect(ctx, i)
	return update.Args, err
}

// Update identifies a release even when different packages use the same launcher.
type Update struct {
	Version string
	Args    []string
}

// Detect reads the version and argv from the same package observation.
// The zero value means no newer release was detected.
func Detect(ctx context.Context, i activation.Installation) (Update, error) {
	if err := ctx.Err(); err != nil {
		return Update{}, err
	}
	if i.Channel == "shell" || i.Source == "" {
		return Update{}, nil
	}
	if !filepath.IsAbs(i.Source) || filepath.Clean(i.Source) != i.Source ||
		!filepath.IsAbs(i.Bin) || filepath.Clean(i.Bin) != i.Bin {
		return Update{}, diagnostic.Selection.Wrap(activation.ErrInvalid)
	}
	selected, err := filepath.EvalSymlinks(i.Bin)
	if err != nil {
		return Update{}, diagnostic.Selection.Wrap(err)
	}
	version, suffix, _ := strings.Cut(filepath.Base(selected), "-")
	if suffix == "" || !release.Stable(version) {
		return Update{}, diagnostic.Selection.Wrap(errors.New("unrecognized managed Delegate installation"))
	}
	next, argv, err := candidate(i)
	if err != nil {
		return Update{}, diagnostic.Selection.Wrap(fmt.Errorf("inspect %s distribution: %w", i.Channel, err))
	}
	if semver.Compare("v"+next, "v"+version) <= 0 {
		return Update{}, nil
	}
	return Update{Version: next, Args: argv}, nil
}

func candidate(i activation.Installation) (string, []string, error) {
	switch i.Channel {
	case "npm":
		version, err := npmVersion(i.Source)
		argv := []string{i.Source, "--activate-package"}
		if i.Node != "" {
			if !filepath.IsAbs(i.Node) || filepath.Clean(i.Node) != i.Node {
				return "", nil, activation.ErrInvalid
			}
			argv = append([]string{i.Node}, argv...)
		}
		return version, argv, diagnostic.NPM.Wrap(err)
	case "homebrew":
		opt := filepath.Dir(filepath.Dir(i.Source))
		if filepath.Base(opt) != "delegation-layer" || filepath.Base(filepath.Dir(opt)) != "opt" ||
			i.Source != filepath.Join(opt, "bin", "delegate") {
			return "", nil, activation.ErrInvalid
		}
		archive, err := release.Homebrew(filepath.Join(opt, "libexec"))
		if err != nil {
			return "", nil, err
		}
		version, err := archive.Version()
		return version, []string{
			i.Source, "upgrade", "--archive", archive.Path, "--archive-sha256", archive.SHA256,
			"--install-dir", i.Bin, "--source", i.Source, "--channel", "homebrew",
		}, err
	default:
		return "", nil, activation.ErrInvalid
	}
}

func npmVersion(source string) (version string, resultErr error) {
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "..", "..", ".."))
	if source != filepath.Join(root, "scripts", "installer", "cli", "launch.mjs") {
		return "", activation.ErrInvalid
	}
	f, err := os.Open(filepath.Join(root, "package.json"))
	if err != nil {
		return "", err
	}
	defer func() { resultErr = errors.Join(resultErr, f.Close()) }()
	data, err := io.ReadAll(io.LimitReader(f, controlrecord.MaxControlRecordSize+1))
	if err != nil {
		return "", err
	}
	if err = controlrecord.ValidateJSONStructure(data); err != nil {
		return "", err
	}
	var manifest struct {
		Name    string            `json:"name"`
		Version string            `json:"version"`
		Bin     map[string]string `json:"bin"`
	}
	if err = json.Unmarshal(data, &manifest); err != nil {
		return "", err
	}
	if !release.Stable(manifest.Version) {
		return "", errors.New("expected a stable Delegate package version")
	}
	if manifest.Name != "delegation-layer" || manifest.Bin["delegate"] != "scripts/installer/cli/launch.mjs" {
		return "", errors.New("unexpected npm package identity or launcher")
	}
	return manifest.Version, nil
}

// HomebrewSource finds the stable opt entry only when it selects this keg.
func HomebrewSource(libexec string) (string, error) {
	if !filepath.IsAbs(libexec) || filepath.Base(libexec) != "libexec" {
		return "", activation.ErrInvalid
	}
	resolved, err := filepath.EvalSymlinks(libexec)
	if err != nil {
		return "", err
	}
	rack := filepath.Dir(filepath.Dir(resolved))
	cellar := filepath.Dir(rack)
	if filepath.Base(rack) != "delegation-layer" || filepath.Base(cellar) != "Cellar" {
		return "", activation.ErrInvalid
	}
	opt := filepath.Join(filepath.Dir(cellar), "opt", "delegation-layer")
	active, err := filepath.EvalSymlinks(filepath.Join(opt, "libexec"))
	if err != nil {
		return "", err
	}
	if active != resolved {
		return "", diagnostic.Formula.Wrap(errors.New("the selected Homebrew Delegate keg has changed"))
	}
	return filepath.Join(opt, "bin", "delegate"), nil
}
