package cgroupread

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cgrouppath"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/kernel"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
)

func TestTruncatedMountinfoIsNeverParsed(t *testing.T) {
	// The first line alone would resolve the target; the file is over the
	// limit, so nothing may be parsed.
	tree := hostTree("0::/a/b\n")
	tree[cgrouppath.MountinfoFile] = file(stdMountinfo + strings.Repeat("x", kernel.MaxMetadataBytes))
	got := readerFor(tree).Sample(pid4242)
	if got.OK || got.Failure() != resourceadmission.ReasonUnreadable {
		t.Fatalf("reading = %+v, want unreadable", got)
	}
	if scope := readerFor(tree).Membership(*pid4242); scope.OK {
		t.Fatalf("membership = %+v, must not resolve from truncated data", scope)
	}
}

func TestOversizedLevelFileMakesOnlyThatObservationUnknown(t *testing.T) {
	tree := hostTree("0::/a/b\n")
	tree["sys/fs/cgroup/a/memory.stat"] = file(strings.Repeat("x", kernel.MaxMetadataBytes+1))
	sample := sampleOf(t, readerFor(tree), pid4242)
	if m := sample.Levels[1].Memory; m.OK || m.Failure() != resourceadmission.ReasonUnreadable {
		t.Fatalf("memory = %+v, want unreadable", m)
	}
	if !sample.Levels[1].CPU.OK || !sample.PSIStallUS.OK {
		t.Fatalf("level %+v psi %+v, want the other observations intact", sample.Levels[1], sample.PSIStallUS)
	}
}

// deepTree has a target nested depth levels below the mount root.
func deepTree(depth int) fstest.MapFS {
	segments := strings.Repeat("/d", depth)
	tree := fstest.MapFS{
		cgrouppath.MountinfoFile:  file(stdMountinfo),
		cgrouppath.SelfCgroupFile: file("0::" + segments + "\n"),
		"proc/4242/cgroup":        file("0::" + segments + "\n"),
	}
	tree["sys/fs/cgroup"+segments+"/memory.pressure"] = file(psiTarget)
	return tree
}

func TestAncestorWalkIsBoundedAndIncompleteCoverageIsReported(t *testing.T) {
	cases := []struct {
		name       string
		depth      int
		wantLevels int
		wantHidden bool
	}{
		{"target plus 127 parents fit", maxObservedAncestors - 1, maxObservedAncestors, false},
		{"one more level is incomplete", maxObservedAncestors, maxObservedAncestors, true},
		{"far deeper stays at the limit", maxObservedAncestors + 400, maxObservedAncestors, true},
	}
	for _, tc := range cases {
		sample := sampleOf(t, readerFor(deepTree(tc.depth)), pid4242)
		if len(sample.Levels) != tc.wantLevels || sample.HiddenAncestors != tc.wantHidden {
			t.Errorf("%s: %d levels hidden %v, want %d and %v", tc.name, len(sample.Levels), sample.HiddenAncestors, tc.wantLevels, tc.wantHidden)
		}
	}
}
