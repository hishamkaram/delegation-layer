//go:build linux

package cgroupref

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func TestCgroupPlanRoundTrip(t *testing.T) {
	want := Locator{
		parent: "/sys/fs/cgroup/user.slice/test",
		dev:    7,
		ino:    11,
		name:   "delegate-v1-0123456789abcdef0123456789abcdef",
	}
	encoded := encodePlan(want)
	got, err := DecodePlan(encoded)
	if err != nil {
		t.Fatalf("DecodePlan: %v", err)
	}
	if got != want {
		t.Fatalf("decoded locator = %#v, want %#v", got, want)
	}
}

func TestCgroupPlanRejectsMalformedIdentity(t *testing.T) {
	valid := encodePlan(Locator{
		parent: "/sys/fs/cgroup/user.slice/test",
		dev:    7,
		ino:    11,
		name:   "delegate-v1-0123456789abcdef0123456789abcdef",
	})
	for _, value := range []string{
		"",
		"cgroup2-plan:bad",
		strings.Replace(valid, ":7:", ":bad:", 1),
		strings.Replace(valid, ":11:", ":0:", 1),
		strings.Replace(valid, "delegate-v1-", "../", 1),
	} {
		if _, err := DecodePlan(value); err == nil {
			t.Fatalf("DecodePlan accepted %q", value)
		}
	}
}

func TestValidatePlannedCgroupParentAcceptsMountRoot(t *testing.T) {
	mountPath := "/sys/fs/cgroup"
	for _, parent := range []string{mountPath, mountPath + "/user.slice/test"} {
		if err := ValidateParent(mountPath, Locator{parent: parent}); err != nil {
			t.Fatalf("parent %q rejected: %v", parent, err)
		}
	}
	for _, parent := range []string{"/sys/fs/cgroup-other", "/tmp"} {
		if err := ValidateParent(mountPath, Locator{parent: parent}); !errors.Is(err, scopeerr.ErrInvalidRef) {
			t.Fatalf("parent %q error = %v, want scopeerr.ErrInvalidRef", parent, err)
		}
	}
}
