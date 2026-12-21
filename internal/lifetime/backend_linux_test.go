//go:build linux

package lifetime_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/nativeproof"
)

func TestLinuxNativeCgroupContainsSetsidDescendant(t *testing.T) { nativeproof.ProveCgroup(t) }
func TestLinuxNativeCgroupDescendantHelper(t *testing.T)         { nativeproof.RunDescendant(t) }
