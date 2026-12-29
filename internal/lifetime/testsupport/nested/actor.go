package nested

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/fixturerecord"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/orphan"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/placementobs"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func Run(t *testing.T, observe placementobs.Observe) {
	mode := os.Getenv(orphan.NestedMode)
	if mode == "" {
		t.Skip("entrypoint for the bounded nested-survival acceptance driver")
	}
	if err := Execute(mode, observe); err != nil {
		t.Fatal(err)
	}
}

func Execute(mode string, observe placementobs.Observe) error {
	switch mode {
	case "inspect":
		pid, err := strconv.Atoi(os.Getenv("DELEGATE_NESTED_FIXTURE_PID"))
		if err != nil || pid <= 1 {
			return errors.New("invalid nested fixture observation PID")
		}
		observation, err := observe(context.Background(), pid, os.Getenv("DELEGATE_NESTED_FIXTURE_SCOPE"))
		if err != nil {
			return err
		}
		observation.IdentityMatches = observation.Present && placementobs.TokensMatch(
			observation.StartToken, os.Getenv("DELEGATE_NESTED_FIXTURE_EXPECTED_TOKEN"))
		return writeNestedFixtureObservation(observation)
	case "compare-identity":
		return writeNestedFixtureObservation(placementobs.Observation{
			IdentityMatches: placementobs.TokensMatch(
				os.Getenv("DELEGATE_NESTED_FIXTURE_OBSERVED_TOKEN"), os.Getenv("DELEGATE_NESTED_FIXTURE_EXPECTED_TOKEN")),
		})
	case "orphan-parent":
		return orphan.Nested()
	case "scope":
		return observeNestedScope()
	case "orphan-child":
		return awaitNestedOrphanRelease(observe)
	default:
		return errors.New("unknown nested fixture mode")
	}
}

func observeNestedScope() error {
	kind := lifetimebackend.Kind(os.Getenv("DELEGATE_NESTED_FIXTURE_KIND"))
	assurance := lifetimebackend.Assurance(os.Getenv("DELEGATE_NESTED_FIXTURE_ASSURANCE"))
	plan, err := lifetimeplan.NewPlan(kind, assurance, os.Getenv("DELEGATE_NESTED_FIXTURE_PLAN"))
	if err != nil {
		return err
	}
	ref, err := lifetime.NewRef(kind, assurance, os.Getenv("DELEGATE_NESTED_FIXTURE_SCOPE_ID"))
	if err != nil {
		return err
	}
	result := placementobs.Observation{}
	if kind == lifetimebackend.KindCgroupV2 {
		ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
		defer cancel()
		scope, openErr := lifetime.OpenRegisteredContext(ctx, plan, ref)
		if openErr != nil && !errors.Is(openErr, scopeerr.ErrScopeAbsent) {
			return openErr
		}
		if scope != nil {
			result.ScopePresent = true
			if err = scope.Release(); err != nil {
				return err
			}
		}
	}
	return writeNestedFixtureObservation(result)
}

func writeNestedFixtureObservation(observation placementobs.Observation) error {
	return fixturerecord.Publish(os.Getenv("DELEGATE_NESTED_FIXTURE_OUTPUT"), false, func(writer io.Writer) error {
		return json.NewEncoder(writer).Encode(observation)
	})
}

func awaitNestedOrphanRelease(observe placementobs.Observe) error {
	deadlineNS, err := strconv.ParseInt(os.Getenv("DELEGATE_NESTED_FIXTURE_DEADLINE_NS"), 10, 64)
	if err != nil {
		return err
	}
	deadline := time.Unix(0, deadlineNS)
	if remaining := time.Until(deadline); remaining <= 0 || remaining > 10*time.Minute {
		return errors.New("invalid nested descendant backstop")
	}
	observation, err := observe(context.Background(), os.Getpid(), "")
	if err != nil {
		return err
	}
	observation.OrphanedFrom, err = strconv.Atoi(os.Getenv("DELEGATE_NESTED_FIXTURE_PARENT_PID"))
	if err != nil {
		return err
	}
	if err = writeNestedFixtureObservation(observation); err != nil {
		return err
	}
	for time.Now().Before(deadline) {
		_, err = os.Stat(os.Getenv("DELEGATE_NESTED_FIXTURE_RELEASE"))
		if err == nil {
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil
}
