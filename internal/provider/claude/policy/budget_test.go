package policy

import (
	"errors"
	"strings"
	"testing"
	"time"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clenv "github.com/hishamkaram/delegation-layer/internal/provider/claude/environment"
	clrequestfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/requestfixture"
)

// The portable profile records no credential window, so it accepts an
// unlimited budget and seals the same effective policy as a finite one.

func TestPortablePolicyAcceptsUnlimitedBudget(t *testing.T) {
	now := time.Unix(2_000_000_000, 0)
	finite := clrequestfixture.Request()
	unlimited := finite
	unlimited.RequestedConfig.Budget, unlimited.BudgetNanos = "unlimited", 0
	environment := clenv.Profile{RuntimeSHA256: strings.Repeat("c", 64), WritableRoots: []string{"/home/fixture/.claude"}}
	want, err := FinalizePortable(finite, environment, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	got, err := FinalizePortable(unlimited, environment, nil, now)
	if err != nil || got.Digest != want.Digest {
		t.Fatalf("portable unlimited policy = %+v, %v; want digest %s", got, err, want.Digest)
	}
	unlimited.BudgetNanos = 1
	if _, err = FinalizePortable(unlimited, environment, nil, now); !errors.Is(err, clcontract.ErrUnsupportedProfile) {
		t.Fatalf("inconsistent budget reached portable policy: %v", err)
	}
}
