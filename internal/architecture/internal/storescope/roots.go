// Package storescope binds durability rules to package trees so a nested
// extraction cannot drop sentinel or record-absence protection.
package storescope

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/architecture/layer"
)

// Roots lists concrete package anchors or namespaces ending in /....
type Roots []string

// Contains matches a complete package path or a descendant.
func (roots Roots) Contains(path string) bool {
	for _, anchor := range roots {
		if layer.Within(path, strings.TrimSuffix(anchor, "/...")) {
			return true
		}
	}
	return false
}

// Missing reports stale anchors. A child must not mask the loss of a
// concrete package. Only a declared namespace may lack its own package.
func (roots Roots) Missing(loaded map[string]bool) []string {
	var missing []string
	for _, anchor := range roots {
		found := loaded[anchor]
		if base, namespace := strings.CutSuffix(anchor, "/..."); namespace {
			for path := range loaded {
				if strings.HasPrefix(path, base+"/") {
					found = true
					break
				}
			}
		}
		if !found {
			missing = append(missing, anchor)
		}
	}
	return missing
}
