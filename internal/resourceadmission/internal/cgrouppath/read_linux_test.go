package cgrouppath

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission/internal/cgroup"
)

func TestParsePlacement(t *testing.T) {
	cases := []struct {
		name   string
		data   string
		want   cgroup.Placement
		reason resourceadmission.Reason
	}{
		{"unified", "0::/system.slice/job.scope\n", cgroup.Placement{}, ""},
		{
			"hybrid memory and cpu in v1", "12:memory:/x\n4:cpu,cpuacct:/x\n0::/y\n",
			cgroup.Placement{MemoryOutside: true, CPUOutside: true},
			"",
		},
		{"hybrid cpuset only", "3:cpuset:/x\n1:name=systemd:/x\n0::/y\n", cgroup.Placement{CPUOutside: true}, ""},
		{"v1 only", "12:memory:/x\n3:cpu:/x\n", cgroup.Placement{}, resourceadmission.ReasonCgroupUnsupported},
		{"empty", "", cgroup.Placement{}, resourceadmission.ReasonCgroupUnsupported},
		{"removed cgroup", "0::/job.scope (deleted)\n", cgroup.Placement{Deleted: true}, ""},
	}
	for _, tc := range cases {
		got, reason := parsePlacement(tc.data)
		if got != tc.want || reason != tc.reason {
			t.Errorf("%s: got %+v %q, want %+v %q", tc.name, got, reason, tc.want, tc.reason)
		}
	}
}
