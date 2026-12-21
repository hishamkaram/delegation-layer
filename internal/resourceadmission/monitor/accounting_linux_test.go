//go:build linux

package monitor

import (
	"context"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/testsupport/memoryload"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cgrouppath"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/groupmemstat"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/kernel"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/measurement"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/psistat"
)

// The fixtures stay well inside the 128MiB limit: 16MiB of clean file cache,
// 16MiB of anonymous memory, 8MiB of tmpfs and 8MiB of dirty file data on top
// of a baseline of a few tens of MiB. Nothing here reaches memory.max, so no
// reclaim, OOM kill or memory guarantee is being tested.
const (
	fixtureCacheBytes    = 16 << 20
	fixtureAnonBytes     = 16 << 20
	fixtureTmpfsBytes    = 8 << 20
	fixtureDirtyBytes    = 8 << 20
	fixtureBudgetBytes   = fixtureCacheBytes + fixtureAnonBytes + fixtureTmpfsBytes + fixtureDirtyBytes
	fixtureHeadroomBytes = 32 << 20
	fixtureShmDir        = "/dev/shm"
	accountingSlackBytes = 4 << 20
)

// memoryAccount is one reading of the container cgroup's own memory files.
type memoryAccount struct {
	current, anon, file, shmem, fileDirty, inactiveFile uint64
	workingSet                                          uint64
	psi                                                 measurement.Reading[uint64]
}

func readMemoryAccount(t *testing.T) memoryAccount {
	t.Helper()
	fsys := os.DirFS("/")
	where, reason := cgrouppath.Resolve(fsys, containerTarget)
	if reason != "" {
		t.Fatalf("container cgroup not located: %s", reason)
	}
	var acct memoryAccount
	var err error
	if acct.current, err = kernel.Uint(fsys, where.Dir, "memory.current"); err != nil {
		t.Fatalf("memory.current: %v", err)
	}
	fields := map[string]*uint64{
		"anon": &acct.anon, "file": &acct.file, "shmem": &acct.shmem,
		"file_dirty": &acct.fileDirty, "inactive_file": &acct.inactiveFile,
	}
	for key, dst := range fields {
		if *dst, err = kernel.Keyed(fsys, where.Dir, "memory.stat", key); err != nil {
			t.Fatalf("memory.stat %s: %v", key, err)
		}
	}
	levels := groupmemstat.Read(fsys, where.Dir)
	if !levels.OK {
		t.Fatalf("memory level unreadable: %s", levels.Failure())
	}
	acct.workingSet = levels.Value.WorkingSet
	acct.psi = psistat.Read(fsys, where)
	return acct
}

func (a memoryAccount) log(t *testing.T, phase string) {
	t.Helper()
	t.Logf("%-12s current %d anon %d file %d shmem %d file_dirty %d inactive_file %d working-set estimate %d psi %+v",
		phase, a.current, a.anon, a.file, a.shmem, a.fileDirty, a.inactiveFile, a.workingSet, a.psi)
}

func TestNativeContainerMemoryAccountingStaysBelowRefusalWithoutPSIStall(t *testing.T) {
	requireOwnedContainer(t)
	containerSample(t)
	base := readMemoryAccount(t)
	base.log(t, "baseline")
	if base.current+fixtureBudgetBytes > containerMemoryBytes-fixtureHeadroomBytes {
		t.Fatalf("baseline memory.current %d leaves no safe room for %d bytes of fixtures", base.current, fixtureBudgetBytes)
	}
	fix := memoryload.New(t)
	fix.File(os.TempDir(), "cache", fixtureCacheBytes, true)
	cached := readMemoryAccount(t)
	cached.log(t, "clean cache")
	requireGrowth(t, "clean file cache", base.file, cached.file, fixtureCacheBytes)
	requireWorkingSetEstimate(t, cached)
	requireNoCgroupMemoryRefusal(t, "clean cache alone")

	fix.Allocate(fixtureAnonBytes)
	anon := readMemoryAccount(t)
	anon.log(t, "anonymous")
	requireGrowth(t, "anonymous memory", cached.anon, anon.anon, fixtureAnonBytes)

	fix.File(fixtureShmDir, "tmpfs", fixtureTmpfsBytes, false)
	tmpfs := readMemoryAccount(t)
	tmpfs.log(t, "tmpfs")
	requireGrowth(t, "tmpfs shared memory", anon.shmem, tmpfs.shmem, fixtureTmpfsBytes)

	fix.File(os.TempDir(), "dirty", fixtureDirtyBytes, false)
	dirty := readMemoryAccount(t)
	dirty.log(t, "dirty data")
	requireWorkingSetEstimate(t, dirty)
	requireNoCgroupMemoryRefusal(t, "all fixtures held")
}

// requireGrowth checks that the kernel accounted at least most of the bytes
// the fixture added to one memory.stat category.
func requireGrowth(t *testing.T, what string, before, after uint64, added int) {
	t.Helper()
	if !accountedGrowth(before, after, uint64(added)) {
		t.Fatalf("%s went from %d to %d bytes, want growth of about %d", what, before, after, added)
	}
}

// accountedGrowth reports whether a category grew from before to after by at
// least added less the accounting slack. A decrease is never growth; the
// check runs before the unsigned subtraction so it cannot wrap.
func accountedGrowth(before, after, added uint64) bool {
	return after >= before && after-before+accountingSlackBytes >= added
}

// requireWorkingSetEstimate checks that the production estimate is the
// documented memory.current - inactive_file, read at nearly the same time,
// and is never presented as a hard-usage figure.
func requireWorkingSetEstimate(t *testing.T, acct memoryAccount) {
	t.Helper()
	later := readMemoryAccount(t)
	low, high := groupmemstat.WorkingSet(min(acct.current, later.current), max(acct.inactiveFile, later.inactiveFile)),
		groupmemstat.WorkingSet(max(acct.current, later.current), min(acct.inactiveFile, later.inactiveFile))
	if acct.workingSet+accountingSlackBytes < low || acct.workingSet > high+accountingSlackBytes {
		t.Fatalf("working-set estimate %d is outside current-inactive_file bounds [%d, %d]", acct.workingSet, low, high)
	}
	if acct.workingSet > acct.current {
		t.Fatalf("working-set estimate %d exceeds memory.current %d", acct.workingSet, acct.current)
	}
}

// requireNoCgroupMemoryRefusal runs a native Check. Moderate headroom use and
// cache with no PSI stall must not refuse on cgroup memory; a kernel without
// PSI must report only the missing-PSI warning.
func requireNoCgroupMemoryRefusal(t *testing.T, when string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), containerCheckWindow)
	defer cancel()
	got, err := NewChecker(resourceadmission.GuardPolicy{}).Check(ctx, selfResolver{})
	if err != nil {
		t.Fatalf("%s: Check error = %v", when, err)
	}
	for _, p := range got.Pressures() {
		if p.Metric == resourceadmission.MetricCgroupMemory {
			t.Fatalf("%s: refused on cgroup memory: %v", when, got.Pressures())
		}
	}
	requireOnlyMissingPSIWarning(t, got)
	psi := readMemoryAccount(t).psi
	missing := containsUnavailable(got.Unavailable(), resourceadmission.Unavailable{Metric: resourceadmission.MetricCgroupMemory, Reason: resourceadmission.ReasonPressureUnavailable})
	if psi.OK == missing && !containsMetric(got.Pressures(), resourceadmission.MetricHostMemory) {
		t.Fatalf("%s: psi readable %t but missing-PSI warning %t", when, psi.OK, missing)
	}
	t.Logf("%s: status %s pressures %v unavailable %v advisories %v", when, got.Status(), got.Pressures(), got.Unavailable(), got.Advisories())
}

func containsUnavailable(all []resourceadmission.Unavailable, want resourceadmission.Unavailable) bool {
	for _, u := range all {
		if u == want {
			return true
		}
	}
	return false
}
