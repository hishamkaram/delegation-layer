//go:build linux

package monitor

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cpustat"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/memstat"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
)

type selfResolver struct{}

func (selfResolver) ResolveTarget(context.Context) (resourceadmission.Target, error) {
	return resourceadmission.Target{Identity: "test-self", PID: os.Getpid()}, nil
}

func TestNativeLinuxReadersReturnRealValues(t *testing.T) {
	memory := memstat.Read(context.Background())
	if !memory.OK || memory.Value.Total == 0 || memory.Value.Available > memory.Value.Total {
		t.Fatalf("memory = %+v, want a real /proc/meminfo reading", memory)
	}
	cpuReading := cpustat.Read(context.Background())
	if !cpuReading.OK || cpuReading.Value.Total <= 0 {
		t.Fatalf("cpu = %+v", cpuReading)
	}
}

func TestNativeLinuxCheckRespectsTheBudgetAndIdentifiesPressure(t *testing.T) {
	started := time.Now()
	got, err := NewChecker(resourceadmission.GuardPolicy{}).Check(context.Background(), selfResolver{})
	if err != nil {
		t.Fatalf("Check error = %v", err)
	}
	if elapsed := time.Since(started); elapsed > checkBudget+time.Second {
		t.Fatalf("Check took %v, want it bounded by %v", elapsed, checkBudget)
	}
	seen := map[resourceadmission.Metric]bool{}
	for _, p := range got.Pressures() {
		seen[p.Metric] = true
	}
	for _, u := range got.Unavailable() {
		seen[u.Metric] = true
	}
	if got.Status() == resourceadmission.StatusPressure && len(seen) == 0 {
		t.Fatal("pressure without a metric")
	}
}

func TestNativeLinuxScopeMatchesProcSelfCgroup(t *testing.T) {
	got, err := NewChecker(resourceadmission.GuardPolicy{}).Scope(context.Background(), selfResolver{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Cgroup == "" {
		t.Skip("no resolvable cgroup v2 membership on this host")
	}
	if _, err := os.Stat(got.Cgroup); err != nil {
		t.Fatalf("scope cgroup %q is not a real directory: %v", got.Cgroup, err)
	}
}

func TestNativeLinuxSampleMapsTheTargetThroughTheDiscoveredMount(t *testing.T) {
	snap := newNativeObserver().observe(context.Background(), &resourceadmission.Target{Identity: "test-self", PID: os.Getpid()})
	if !snap.Cgroup.OK {
		t.Skipf("no resolvable cgroup v2 membership on this host: %s", snap.Cgroup.Failure())
	}
	sample := snap.Cgroup.Value
	if len(sample.Levels) == 0 || "/"+sample.Levels[0].Path != sample.Path {
		t.Fatalf("path %q levels %v, want the first level to be the target directory", sample.Path, sample.Levels)
	}
	if _, err := os.Stat(sample.Path); err != nil {
		t.Fatalf("target cgroup %q is not a directory on this host: %v", sample.Path, err)
	}
	if !snap.CPU.OK || !snap.Memory.OK {
		t.Fatalf("host readings unavailable: cpu %v memory %v", snap.CPU.Failure(), snap.Memory.Failure())
	}
}
