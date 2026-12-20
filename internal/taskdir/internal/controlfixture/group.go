package controlfixture

import (
	"io"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

// Open creates a private store and its inspection group. Both handles are
// returned with cleanup registered in reverse acquisition order.
func Open[D io.Closer, S interface {
	io.Closer
	OpenInspectionGroup(bool) (D, error)
}](t *testing.T, initStore func(string) (S, error)) (S, D) {
	t.Helper()
	s := storefixture.Open(t, initStore)
	d, err := s.OpenInspectionGroup(true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, d.Close()) })
	return s, d
}

// GroupPath identifies the inspection group prepared by Open.
func GroupPath(root string) string { return filepath.Join(root, "inspection-group") }
