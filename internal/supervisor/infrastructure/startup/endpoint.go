package startup

import (
	"path/filepath"
	"strconv"
	"strings"
)

// OwnerEndpointPath has one canonical encoder. The reserved root-level
// namespace is thirteen lowercase base36 characters, without a prefix. Names
// are never decoded; publication validation re-encodes the exact intent sequence.
// A fresh leaf is not permission to overlap owners or bypass successor checks.
func OwnerEndpointPath(root string, sequence uint64) string {
	value := strconv.FormatUint(sequence, 36)
	return filepath.Join(root, strings.Repeat("0", 13-len(value))+value)
}

// OwnerEndpointPathBytes derives the fixed native byte budget using sequence
// one as representative. It observes no socket and asserts no platform support.
func OwnerEndpointPathBytes(root string) int { return len(OwnerEndpointPath(root, 1)) }
