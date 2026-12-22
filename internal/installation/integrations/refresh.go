// Package integrations refreshes only existing, unchanged global skill data.
// It has no authority over provider configuration, trust or plugin installation.
package integrations

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/mod/semver"
	"golang.org/x/sys/unix"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/installation/integrations/documents"
	"github.com/hishamkaram/delegation-layer/internal/installation/integrations/internal/replacement"
	"github.com/hishamkaram/delegation-layer/internal/installation/release"
	"github.com/hishamkaram/delegation-layer/internal/pathstate"
)

type Result struct {
	Item   string `json:"item"`
	Status string `json:"status"`
	Action string `json:"action,omitempty"`
}

const review = "Review the existing global skill and its local changes before updating it with the original installer."

// RefreshSelected runs after activation. Pending integration work never requests
// another native activation, updates trust, or re-enables a removed item.
func RefreshSelected(ctx context.Context, executable, version string) ([]Result, error) {
	if !filepath.IsAbs(executable) || filepath.Base(executable) != "delegate" || !release.Stable(version) {
		return nil, errors.New("missing selected Delegate release identity")
	}
	return refresh(ctx, func() (documents.Bundle, error) { return documents.Load(ctx, executable, version) })
}

func refresh(ctx context.Context, load func() (documents.Bundle, error)) ([]Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil || !filepath.IsAbs(home) {
		return nil, errors.Join(os.ErrInvalid, err)
	}
	results := pluginNotices(home)
	registry := filepath.Join(home, ".local/share/delegation-layer/integrations")
	owner, err := directory(registry)
	if pathstate.OnlyMissing(err) {
		return results, nil
	}
	if err != nil {
		return results, err
	}
	if owner.Mode&0o077 != 0 {
		return append(results, Result{Item: "global skills", Status: "pending", Action: "Check ownership and permissions of your Delegate integration receipts."}), nil
	}
	entries, err := os.ReadDir(registry)
	if err != nil {
		return results, err
	}
	if len(entries) == 0 {
		return results, nil
	}
	bundle, err := load()
	if err != nil {
		return results, err
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		if err = ctx.Err(); err != nil {
			return results, err
		}
		results = append(results, refreshRecord(ctx, home, filepath.Join(registry, entry.Name()), bundle))
	}
	return results, ctx.Err()
}

func refreshRecord(ctx context.Context, home, path string, bundle documents.Bundle) Result {
	pending := Result{Item: "global skill", Status: "pending", Action: review}
	receipt, err := document(path)
	if err != nil || receipt.Before.Mode&0o077 != 0 {
		return pending
	}
	var record registration
	if controlrecord.DecodeStrict(receipt.Data, &record) != nil || !record.valid(filepath.Base(path)) {
		return pending
	}
	pending.Item = record.Target
	version := bundle.Version
	if semver.Compare("v"+version, "v"+record.Version) < 0 {
		return pending
	}
	changes, err := plan(home, &record, bundle)
	if err != nil {
		return pending
	}
	if len(changes) == 0 {
		return Result{Item: record.Target, Status: "current"}
	}
	if version == record.Version {
		return pending
	}
	record.Version = version
	receipt.Data, err = controlrecord.MarshalCanonical(record)
	if err != nil {
		return pending
	}
	if err = replacement.Apply(ctx, append(changes, receipt)); err != nil {
		pending.Action = "Review the global skill and update receipt after an incomplete file replacement."
		return pending
	}
	return Result{Item: record.Target, Status: "updated"}
}

// A cache is a hint, not proof of installation or permission to change it.
func pluginNotices(home string) []Result {
	var results []Result
	for _, item := range []struct{ provider, key, dir string }{
		{"Codex", "CODEX_HOME", ".codex"}, {"Claude Code", "CLAUDE_CONFIG_DIR", ".claude"},
	} {
		root := os.Getenv(item.key)
		if root == "" {
			root = filepath.Join(home, item.dir)
		}
		if !filepath.IsAbs(root) {
			continue
		}
		path := filepath.Join(root, "plugins/cache/delegation-layer/delegation-layer")
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			continue
		}
		results = append(results, Result{
			Item: item.provider + " plugin", Status: "pending",
			Action: "Check the Delegate plugin in " + item.provider + " and review any new permissions before updating it.",
		})
	}
	return results
}

func directory(path string) (unix.Stat_t, error) {
	var info unix.Stat_t
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return info, err
	}
	if resolved != path {
		return info, os.ErrInvalid
	}
	if err = unix.Lstat(path, &info); err != nil {
		return info, err
	}
	if int(info.Uid) != os.Geteuid() || info.Mode&unix.S_IFMT != unix.S_IFDIR || info.Mode&0o022 != 0 {
		return info, os.ErrPermission
	}
	return info, nil
}
