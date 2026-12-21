package cgroupread

import (
	"strconv"
	"testing"
	"testing/fstest"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cgrouppath"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/psistat"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/samplefixture"
)

const (
	psiTarget   = "some avg10=0.00 avg60=0.00 avg300=0.00 total=111\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=1\n"
	psiAncestor = "some avg10=9.00 avg60=9.00 avg300=9.00 total=999999\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=1\n"
)

func file(text string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(text)} }

func num(v uint64) string { return strconv.FormatUint(v, 10) + "\n" }

const stdMountinfo = "36 35 0:30 / /sys/fs/cgroup rw,nosuid - cgroup2 cgroup2 rw\n"

// treeAt builds a cgroup v2 mount at point (no leading slash): a limited
// ancestor "a" with an unlimited target "a/b" and a hot sibling "a/s". The
// mount root has no memory.max and a cpuset, like a real host root.
func treeAt(point string) fstest.MapFS {
	files := map[string]string{
		"cgroup.controllers":    "cpuset cpu memory\n",
		"cpuset.cpus.effective": "0-3\n",
		"cpu.stat":              "usage_usec 5000000\nuser_usec 1\n",
		"a/cgroup.events":       "populated 1\n",
		"a/memory.max":          num(2 * samplefixture.GiB),
		"a/memory.high":         "max\n",
		"a/memory.current":      num(1500 << 20),
		"a/memory.stat":         "anon 1\ninactive_file " + num(500<<20),
		"a/memory.pressure":     psiAncestor,
		"a/cpu.max":             "200000 100000\n",
		"a/cpu.stat":            "usage_usec 900\n",
		"a/b/cgroup.events":     "populated 1\n",
		"a/b/memory.pressure":   psiTarget,
		"a/b/cpu.stat":          "usage_usec 1\n",
		"a/s/cgroup.events":     "populated 1\n",
		"a/s/memory.pressure":   psiAncestor,
	}
	tree := fstest.MapFS{}
	for name, text := range files {
		tree[point+"/"+name] = file(text)
	}
	return tree
}

// hostTree is a standard host: cgroup2 at /sys/fs/cgroup, process 4242 in
// /a/b.
func hostTree(membership string) fstest.MapFS {
	tree := treeAt("sys/fs/cgroup")
	tree[cgrouppath.MountinfoFile] = file(stdMountinfo)
	tree["proc/4242/cgroup"] = file(membership)
	tree[cgrouppath.SelfCgroupFile] = file("0::/a/b\n")
	return tree
}

func readerFor(tree fstest.MapFS) Reader { return New(tree) }

func sampleOf(t *testing.T, reader Reader, target *resourceadmission.Target) measurement.CgroupSample {
	t.Helper()
	got := reader.Sample(target)
	if !got.OK {
		t.Fatalf("sample unavailable: %s", got.Failure())
	}
	return got.Value
}

func TestSampleReadsTargetPSIFromTheTargetCgroupOnly(t *testing.T) {
	reader := readerFor(hostTree("0::/a/b\n"))
	sample := sampleOf(t, reader, &resourceadmission.Target{Identity: "i", PID: 4242})
	if sample.Path != "/sys/fs/cgroup/a/b" || len(sample.Levels) != 3 {
		t.Fatalf("path = %q levels = %d, want /sys/fs/cgroup/a/b and 3 levels", sample.Path, len(sample.Levels))
	}
	if psi := sample.PSIStallUS; !psi.OK || psi.Value != 111 {
		t.Fatalf("psi = %+v, want the target's own 111, not the ancestor's or sibling's", psi)
	}
}

func TestSampleReadsMemoryLimitsAndWorkingSetEstimatePerLevel(t *testing.T) {
	reader := readerFor(hostTree("0::/a/b\n"))
	sample := sampleOf(t, reader, &resourceadmission.Target{Identity: "i", PID: 4242})
	if mem := sample.Levels[0].Memory; !mem.OK || mem.Value.Max.Set {
		t.Fatalf("target memory = %+v, want unlimited", mem)
	}
	ancestor := sample.Levels[1].Memory
	if !ancestor.OK || ancestor.Value.Max != (measurement.Limit{Bytes: 2 * samplefixture.GiB, Set: true}) || ancestor.Value.WorkingSet != 1000<<20 {
		t.Fatalf("ancestor memory = %+v, want working-set estimate current-inactive_file", ancestor)
	}
	if ancestor.Value.High.Set {
		t.Fatalf("memory.high = %+v, want unset for max", ancestor.Value.High)
	}
}

func TestSampleReadsCPUCapacityAndOwnUsagePerConstrainedLevel(t *testing.T) {
	reader := readerFor(hostTree("0::/a/b\n"))
	sample := sampleOf(t, reader, &resourceadmission.Target{Identity: "i", PID: 4242})
	quota := sample.Levels[1].CPU
	if !quota.OK || !quota.Value.HasQuota || quota.Value.QuotaCPUs != 2 || quota.Value.UsageUS != 900 {
		t.Fatalf("ancestor cpu = %+v, want 2 cpus and the ancestor's own usage", quota)
	}
	root := sample.Levels[2].CPU
	if !root.OK || root.Value.CPUSetCPUs != 4 || root.Value.UsageUS != 5_000_000 {
		t.Fatalf("root cpu = %+v, want cpuset 4 with usage", root)
	}
	if target := sample.Levels[0].CPU; !target.OK || target.Value.UsageUS != 0 {
		t.Fatalf("unconstrained target cpu = %+v, want usage not read", target)
	}
}

func hostTreeWith(mutate func(fstest.MapFS)) Reader {
	tree := hostTree("0::/a/b\n")
	mutate(tree)
	return readerFor(tree)
}

var pid4242 = &resourceadmission.Target{Identity: "i", PID: 4242}

func TestSampleUnavailability(t *testing.T) {
	cases := []struct {
		name   string
		reader Reader
		target *resourceadmission.Target
		want   resourceadmission.Reason
	}{
		{"no target", readerFor(hostTree("0::/a/b\n")), nil, resourceadmission.ReasonTargetUnavailable},
		{"no cgroup2 mount", hostTreeWith(func(m fstest.MapFS) {
			m[cgrouppath.MountinfoFile] = file("30 1 0:26 / /sys/fs/cgroup rw - tmpfs tmpfs rw\n")
		}), pid4242, resourceadmission.ReasonScopeUnresolved},
		{"process gone", hostTreeWith(func(m fstest.MapFS) { delete(m, "proc/4242/cgroup") }), pid4242, resourceadmission.ReasonScopeUnresolved},
		{"v1 membership only", readerFor(hostTree("3:memory:/a\n")), pid4242, resourceadmission.ReasonCgroupUnsupported},
		{"removed cgroup", readerFor(hostTree("0::/a/b (deleted)\n")), pid4242, resourceadmission.ReasonScopeUnresolved},
		{"cgroup directory missing", readerFor(hostTree("0::/a/gone\n")), pid4242, resourceadmission.ReasonScopeUnresolved},
		{"path outside the mount", readerFor(hostTree("0::/../../other\n")), pid4242, resourceadmission.ReasonScopeUnresolved},
		{"explicit path escapes", readerFor(hostTree("0::/a/b\n")), &resourceadmission.Target{Identity: "i", CgroupPath: "/a/../.."}, resourceadmission.ReasonScopeUnresolved},
		{"mountinfo unreadable", hostTreeWith(func(m fstest.MapFS) { delete(m, cgrouppath.MountinfoFile) }), pid4242, resourceadmission.ReasonCgroupUnsupported},
	}
	for _, tc := range cases {
		got := tc.reader.Sample(tc.target)
		if got.OK || got.Failure() != tc.want {
			t.Errorf("%s: reading = %+v, want unavailable %q", tc.name, got, tc.want)
		}
	}
}

func TestSampleUsesExplicitPathOnlyWithoutPID(t *testing.T) {
	tree := hostTree("0::/a/s\n")
	reader := readerFor(tree)
	byPath := reader.Sample(&resourceadmission.Target{Identity: "i", CgroupPath: "/a/b"})
	if !byPath.OK || byPath.Value.Path != "/sys/fs/cgroup/a/b" {
		t.Fatalf("by path = %+v", byPath)
	}
	byPID := reader.Sample(&resourceadmission.Target{Identity: "i", PID: 4242, CgroupPath: "/a/b"})
	if !byPID.OK || byPID.Value.Path != "/sys/fs/cgroup/a/s" {
		t.Fatalf("by pid = %+v, want the PID's membership to win", byPID)
	}
}

// containerTree is a private cgroup namespace: the process sees its own
// cgroup as "/" and the cgroup2 mount is rooted there.
func containerTree(mountpoint, mountRoot, membership string) fstest.MapFS {
	tree := treeAt(mountpoint)
	tree["proc/4242/cgroup"] = file(membership)
	tree[cgrouppath.SelfCgroupFile] = file(membership)
	tree[cgrouppath.MountinfoFile] = file("40 30 0:31 " + mountRoot + " /" + mountpoint + " rw - cgroup2 cgroup2 rw\n")
	return tree
}

func TestSampleFollowsNonStandardMountPoints(t *testing.T) {
	tree := containerTree("mnt/odd cg", "/", "0::/a/b\n")
	tree[cgrouppath.MountinfoFile] = file("40 30 0:31 / /mnt/odd\\040cg rw - cgroup2 cgroup2 rw\n")
	got := sampleOf(t, readerFor(tree), pid4242)
	if got.Path != "/mnt/odd cg/a/b" || len(got.Levels) != 3 || got.HiddenAncestors {
		t.Fatalf("sample = path %q levels %d hidden %v", got.Path, len(got.Levels), got.HiddenAncestors)
	}
	if ancestor := got.Levels[1].Memory; !ancestor.OK || ancestor.Value.Max.Bytes != 2*samplefixture.GiB {
		t.Fatalf("ancestor memory = %+v, want limits read from the discovered mount", ancestor)
	}
}

func TestSampleInACgroupNamespaceStopsAtTheNamespaceRoot(t *testing.T) {
	// The namespace root "/" is cgroup "a" of the real tree, mounted at the
	// standard path, so the target "/b" is one level below it.
	tree := containerTree("sys/fs/cgroup", "/", "0::/b\n")
	for name, f := range treeAt("sys/fs/cgroup") {
		tree[name] = f
	}
	tree["sys/fs/cgroup/b/memory.pressure"] = file(psiTarget)
	tree["sys/fs/cgroup/b/cpu.stat"] = file("usage_usec 1\n")
	got := sampleOf(t, readerFor(tree), pid4242)
	if got.Path != "/sys/fs/cgroup/b" || len(got.Levels) != 2 || got.HiddenAncestors {
		t.Fatalf("sample = path %q levels %d hidden %v, want target plus namespace root", got.Path, len(got.Levels), got.HiddenAncestors)
	}
}

func TestSampleWithASubtreeMountMarksHiddenAncestors(t *testing.T) {
	// Only cgroup "/a" is mounted, at /mnt/cg; its limit is the mount root's.
	tree := fstest.MapFS{
		"proc/4242/cgroup":         file("0::/a/b\n"),
		cgrouppath.SelfCgroupFile:  file("0::/a/b\n"),
		cgrouppath.MountinfoFile:   file("40 30 0:31 /a /mnt/cg rw - cgroup2 cgroup2 rw\n"),
		"mnt/cg/memory.max":        file(num(2 * samplefixture.GiB)),
		"mnt/cg/memory.current":    file(num(1500 << 20)),
		"mnt/cg/memory.stat":       file("inactive_file " + num(500<<20)),
		"mnt/cg/b/cpu.stat":        file("usage_usec 1\n"),
		"mnt/cg/b/memory.pressure": file(psiTarget),
	}
	got := sampleOf(t, readerFor(tree), pid4242)
	if !got.HiddenAncestors || len(got.Levels) != 2 {
		t.Fatalf("sample = levels %d hidden %v, want the mount root a and target b with hidden ancestors", len(got.Levels), got.HiddenAncestors)
	}
	if limited := got.Levels[1].Memory; !limited.OK || limited.Value.Max.Bytes != 2*samplefixture.GiB {
		t.Fatalf("mount root memory = %+v, want the subtree root's own limit", limited)
	}
}

func TestSampleRefusesScopesTheMountCannotPlace(t *testing.T) {
	cases := map[string]struct{ mountRoot, membership string }{
		"membership outside the namespace": {"/", "0::/../../init.scope\n"},
		"mount root is a sibling":          {"/other", "0::/a/b\n"},
		"mount root only a name prefix":    {"/a/bb", "0::/a/b\n"},
	}
	for name, tc := range cases {
		got := readerFor(containerTree("sys/fs/cgroup", tc.mountRoot, tc.membership)).Sample(pid4242)
		if got.OK || got.Failure() != resourceadmission.ReasonScopeUnresolved {
			t.Errorf("%s: reading = %+v, want scope_unresolved", name, got)
		}
		if scope := readerFor(containerTree("sys/fs/cgroup", tc.mountRoot, tc.membership)).Membership(*pid4242); scope.OK || scope.Value != "" {
			t.Errorf("%s: membership = %+v, must not invent a scope", name, scope)
		}
	}
}

func TestSampleSkipsAnUnrelatedCgroup2MountAndUsesTheOneThatPlacesTheTarget(t *testing.T) {
	tree := hostTree("0::/a/b\n")
	tree[cgrouppath.MountinfoFile] = file("50 30 0:40 /other /mnt/other rw - cgroup2 cgroup2 rw\n" + stdMountinfo)
	if got := readerFor(tree).Sample(pid4242); !got.OK {
		t.Fatalf("sample unavailable: %s", got.Failure())
	}
}

func TestHybridControllersOutsideV2AreUnknownNeverObserved(t *testing.T) {
	membership := "12:memory:/a/b\n4:cpu,cpuacct:/a/b\n3:cpuset:/a/b\n1:name=systemd:/a/b\n0::/a/b\n"
	got := sampleOf(t, readerFor(hostTree(membership)), pid4242)
	if got.PSIStallUS.OK || got.PSIStallUS.Failure() != resourceadmission.ReasonCgroupUnsupported {
		t.Fatalf("psi = %+v, want cgroup_unsupported", got.PSIStallUS)
	}
	for _, level := range got.Levels {
		if level.Memory.OK || level.CPU.OK || level.Memory.Failure() != resourceadmission.ReasonCgroupUnsupported || level.CPU.Failure() != resourceadmission.ReasonCgroupUnsupported {
			t.Fatalf("level %s = %+v, want both dimensions unsupported", level.Path, level)
		}
	}
}

func TestOnlyTheControllersOutsideV2AreMarkedUnsupported(t *testing.T) {
	got := sampleOf(t, readerFor(hostTree("4:cpu,cpuacct:/a/b\n0::/a/b\n")), pid4242)
	if !got.Levels[1].Memory.OK || got.Levels[1].CPU.OK {
		t.Fatalf("ancestor = %+v, want memory read from v2 and cpu unsupported", got.Levels[1])
	}
}

func TestPSISourceDistinguishesRealRootNamespaceRootAndTarget(t *testing.T) {
	const hostPSI = "some avg10=0.00 avg60=0.00 avg300=0.00 total=777\n"
	realRoot := func() fstest.MapFS {
		tree := hostTree("0::/\n")
		tree[psistat.HostPressure] = file(hostPSI)
		return tree
	}
	t.Run("real root has no pressure file and uses host PSI", func(t *testing.T) {
		got := sampleOf(t, readerFor(realRoot()), pid4242)
		if !got.PSIStallUS.OK || got.PSIStallUS.Value != 777 {
			t.Fatalf("psi = %+v, want /proc/pressure/memory", got.PSIStallUS)
		}
	})
	t.Run("namespace root with its own pressure file keeps it", func(t *testing.T) {
		tree := realRoot()
		tree["sys/fs/cgroup/memory.pressure"] = file(psiTarget)
		tree["sys/fs/cgroup/cgroup.events"] = file("populated 1\n")
		if got := sampleOf(t, readerFor(tree), pid4242); got.PSIStallUS.Value != 111 {
			t.Fatalf("psi = %+v, want the cgroup's own 111", got.PSIStallUS)
		}
	})
	t.Run("namespace root without pressure file is unavailable, not host PSI", func(t *testing.T) {
		tree := realRoot()
		tree["sys/fs/cgroup/cgroup.events"] = file("populated 1\n")
		got := sampleOf(t, readerFor(tree), pid4242)
		if got.PSIStallUS.OK || got.PSIStallUS.Failure() != resourceadmission.ReasonPressureUnavailable {
			t.Fatalf("psi = %+v, want pressure_unavailable", got.PSIStallUS)
		}
	})
	t.Run("non-root target never falls back to host PSI", func(t *testing.T) {
		tree := hostTree("0::/a/b\n")
		tree[psistat.HostPressure] = file(hostPSI)
		delete(tree, "sys/fs/cgroup/a/b/memory.pressure")
		got := sampleOf(t, readerFor(tree), pid4242)
		if got.PSIStallUS.OK {
			t.Fatalf("psi = %+v, want unavailable", got.PSIStallUS)
		}
	})
}

type fileFault struct {
	name   string
	mutate func(fstest.MapFS)
	check  func(*testing.T, measurement.CgroupSample)
}

func faultPressureMissing(t *testing.T, s measurement.CgroupSample) {
	if s.PSIStallUS.OK || s.PSIStallUS.Failure() != resourceadmission.ReasonPressureUnavailable {
		t.Errorf("psi = %+v, want pressure_unavailable", s.PSIStallUS)
	}
}

func faultPressureMalformed(t *testing.T, s measurement.CgroupSample) {
	if s.PSIStallUS.Failure() != resourceadmission.ReasonMalformed {
		t.Errorf("psi = %+v, want malformed", s.PSIStallUS)
	}
}

func faultOnlyMemoryMalformed(t *testing.T, s measurement.CgroupSample) {
	if s.Levels[1].Memory.OK || s.Levels[1].Memory.Failure() != resourceadmission.ReasonMalformed || !s.Levels[1].CPU.OK {
		t.Errorf("ancestor = %+v, want only memory malformed", s.Levels[1])
	}
}

func faultMemoryUnavailable(t *testing.T, s measurement.CgroupSample) {
	if s.Levels[1].Memory.OK {
		t.Errorf("memory = %+v, want unavailable", s.Levels[1].Memory)
	}
}

func faultOnlyCPUUnavailable(t *testing.T, s measurement.CgroupSample) {
	if s.Levels[1].CPU.OK || !s.Levels[1].Memory.OK {
		t.Errorf("ancestor = %+v, want only cpu unavailable", s.Levels[1])
	}
}

func faultWorkingSetZero(t *testing.T, s measurement.CgroupSample) {
	if m := s.Levels[1].Memory; !m.OK || m.Value.WorkingSet != 0 {
		t.Errorf("memory = %+v, want working set 0", m)
	}
}

func faultHighOnly(t *testing.T, s measurement.CgroupSample) {
	if m := s.Levels[1].Memory; !m.OK || m.Value.Max.Set || !m.Value.High.Set || m.Value.WorkingSet != 1000<<20 {
		t.Errorf("memory = %+v, want high set with estimate", m)
	}
}

func TestSampleKeepsOtherMetricsWhenOneFileIsBad(t *testing.T) {
	cases := []fileFault{
		{"missing target pressure file", func(m fstest.MapFS) { delete(m, "sys/fs/cgroup/a/b/memory.pressure") }, faultPressureMissing},
		{"malformed pressure file", func(m fstest.MapFS) { m["sys/fs/cgroup/a/b/memory.pressure"] = file("garbage") }, faultPressureMalformed},
		{"malformed memory.max", func(m fstest.MapFS) { m["sys/fs/cgroup/a/memory.max"] = file("lots") }, faultOnlyMemoryMalformed},
		{"missing memory.current for a limited level", func(m fstest.MapFS) { delete(m, "sys/fs/cgroup/a/memory.current") }, faultMemoryUnavailable},
		{"missing cpu.stat for a quota level", func(m fstest.MapFS) { delete(m, "sys/fs/cgroup/a/cpu.stat") }, faultOnlyCPUUnavailable},
		{"inactive_file above current saturates", func(m fstest.MapFS) { m["sys/fs/cgroup/a/memory.current"] = file("10\n") }, faultWorkingSetZero},
		{"high only still reads the estimate", func(m fstest.MapFS) {
			delete(m, "sys/fs/cgroup/a/memory.max")
			m["sys/fs/cgroup/a/memory.high"] = file(num(samplefixture.GiB))
		}, faultHighOnly},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tree := hostTree("0::/a/b\n")
			tc.mutate(tree)
			tc.check(t, sampleOf(t, readerFor(tree), pid4242))
		})
	}
}

func TestMembershipReadsCurrentPath(t *testing.T) {
	reader := readerFor(hostTree("0::/a/s\n"))
	if got := reader.Membership(resourceadmission.Target{Identity: "i", PID: 4242}); !got.OK || got.Value != "/sys/fs/cgroup/a/s" {
		t.Fatalf("membership = %+v", got)
	}
	if got := reader.Membership(resourceadmission.Target{Identity: "i", CgroupPath: "/a/b"}); !got.OK || got.Value != "/sys/fs/cgroup/a/b" {
		t.Fatalf("explicit membership = %+v", got)
	}
	if got := reader.Membership(resourceadmission.Target{Identity: "i", PID: 1}); got.OK {
		t.Fatalf("membership = %+v, want unavailable for a missing process", got)
	}
	if got := reader.Membership(resourceadmission.Target{Identity: "i", CgroupPath: "/a/gone"}); got.OK || got.Value != "" {
		t.Fatalf("membership = %+v, must not invent a scope for a missing cgroup", got)
	}
}
