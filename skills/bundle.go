// Package skills exposes the release's read-only skill documentation. Native
// plugins, callbacks, permissions and routing configuration remain external.
package skills

import (
	"embed"
	"encoding/json"
	"io/fs"
	"strings"
)

//go:embed global-paths.json
var paths []byte

// GlobalPath checks the npm installer's default per-user destinations. Custom
// paths are outside the scope of automatic updates, even with a receipt.
func GlobalPath(path string) bool {
	var catalog map[string][]string
	if err := json.Unmarshal(paths, &catalog); err != nil {
		return false
	}
	for _, parts := range catalog {
		if strings.Join(parts, "/") == path {
			return true
		}
	}
	return false
}

//go:embed agent-integration/SKILL.md agent-integration/evals/*.json agent-integration/examples/*.md
//go:embed agent-integration/references/*.md agent-integration/references/routing-rule.json
//go:embed delegate-upgrade/SKILL.md delegate-upgrade/references/*.md
var documents embed.FS

// Documents returns an immutable view of the bundled, non-executable inputs.
func Documents() fs.FS { return documents }
