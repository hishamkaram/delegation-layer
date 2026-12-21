package release

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract/internal/testsupport/contractfixture"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
)

func TestRepeatedReleaseIsIdempotentOnlyForTheSameFact(t *testing.T) {
	stored := scheduleoccurrence.Release{ReleasedAt: contractfixture.At(400), Kind: scheduleoccurrence.ReleaseClosed, Ref: contractfixture.DigestOf('e')}
	retry := scheduleoccurrence.Release{ReleasedAt: contractfixture.At(450), Kind: scheduleoccurrence.ReleaseClosed, Ref: contractfixture.DigestOf('e')}
	if err := CheckRepeatedRelease(stored, retry); err != nil {
		t.Fatalf("idempotent retry rejected: %v", err)
	}
	for name, requested := range map[string]scheduleoccurrence.Release{
		"other kind":      {ReleasedAt: contractfixture.At(400), Kind: scheduleoccurrence.ReleaseNotCreated, Ref: "resource_pressure"},
		"other reference": {ReleasedAt: contractfixture.At(400), Kind: scheduleoccurrence.ReleaseClosed, Ref: contractfixture.DigestOf('f')},
	} {
		if err := CheckRepeatedRelease(stored, requested); !errors.Is(err, contract.ErrConflict) {
			t.Errorf("%s: err=%v, want ErrConflict", name, err)
		}
	}
}
