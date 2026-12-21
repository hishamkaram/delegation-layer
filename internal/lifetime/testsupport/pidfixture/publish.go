//go:build linux || darwin

package pidfixture

import (
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/fixturerecord"
)

// Publish closes the complete payload before atomically exposing its
// final name. Readers must never observe the empty create-before-write window
// that race instrumentation can make visible.
func Publish(path string, pid int) error {
	return fixturerecord.Replace(path, []byte(strconv.Itoa(pid)+"\n"))
}
