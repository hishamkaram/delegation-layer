package hostoptions_test

import (
	"context"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/hostoptions"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/hostfixture"

	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
)

func TestInfrastructurePreparationCommitUsesGrantWithoutRecordingStart(t *testing.T) {
	fixture := hostfixture.New(t)
	guardCalls, commits := 0, 0
	guard := hostfixture.Guard(func(ctx context.Context, root string, commit func() error) error {
		guardCalls++
		if ctx != t.Context() || root != fixture.Origin.Root() {
			t.Fatal("commit grant lost the accepted context or root")
		}
		return commit()
	})
	_, wait := hostfixture.Inert()
	options, observation, err := hostoptions.Prepare(fixture.Origin, fixture.Artifacts, fixture.Selected, guard, wait, hostfixture.Callbacks())
	if err != nil {
		t.Fatal(err)
	}
	if options.PrivateGenerationGuard == nil {
		t.Fatal("resident options omitted the generation commit grant")
	}
	if err = options.PrivateGenerationGuard.GuardPrivateGenerationCommit(t.Context(), fixture.Origin.Root(), func() error { commits++; return nil }); err != nil {
		t.Fatal(err)
	}
	if guardCalls != 1 || commits != 1 || observation.Disposition() != (infradisposition.Disposition{}) {
		t.Fatal("publication was not granted exactly once or claimed native Start/readiness")
	}
}
