package infrastructure

import (
	"errors"
	"os/exec"
	"slices"
	"testing"

	processplacement "github.com/hishamkaram/delegation-layer/internal/lifetime/placement"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
)

// A relayed birth uses the original caller's environment and the staged
// context, never the helper's own environment or a relayed context body.
func TestForwardedBirthUsesRelayedEnvironmentAndStagedContext(t *testing.T) {
	f := producerFixture(t)
	releaseProducerFixtureLease(t, f)
	reference, err := StageLaunchContext(t.Context(), f.journal.store, f.request.Context)
	if err != nil {
		t.Fatal(err)
	}
	relayed := []string{"HOME=/Users/caller", "SSH_CONNECTION=caller", "LATIN=caf\xe9"}
	refused := errors.New("owned native boundary refusal")
	starts := 0
	attempt, err := establishForwardedOutside(t.Context(), f.journal.store, ForwardedEstablishment{
		Context: reference, Initial: f.request.Initial, Deadline: f.request.Deadline, Environment: relayed,
	}, f.host, producerNative{start: func(command *exec.Cmd) error {
		starts++
		if !slices.Equal(command.Env, relayed) {
			t.Errorf("birth environment %q, want relayed caller environment", command.Env)
		}
		return refused
	}})
	ownProducerAttempt(t, attempt)
	if !errors.Is(err, refused) || starts != 1 || attempt == nil || attempt.Reference().Sequence != 1 {
		t.Fatalf("starts=%d err=%v", starts, err)
	}
}

func TestForwardedBirthRefusesContainedOrUnstagedRequests(t *testing.T) {
	f := producerFixture(t)
	releaseProducerFixtureLease(t, f)
	reference, err := StageLaunchContext(t.Context(), f.journal.store, f.request.Context)
	if err != nil {
		t.Fatal(err)
	}
	unstaged := infralaunch.LaunchContextReference{SHA256: "0000000000000000000000000000000000000000000000000000000000000000"}
	for name, tc := range map[string]struct {
		context     infralaunch.LaunchContextReference
		environment []string
	}{
		"contained caller": {reference, []string{"DELEGATION_LAYER_PROCESS_SCOPE=pg:11111111111111111111111111111111"}},
		"unstaged context": {unstaged, []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			attempt, err := establishForwardedOutside(t.Context(), f.journal.store, ForwardedEstablishment{
				Context: tc.context, Initial: f.request.Initial, Deadline: f.request.Deadline, Environment: tc.environment,
			}, f.host, producerNative{start: func(*exec.Cmd) error { t.Error("unexpected Start"); return nil }})
			ownProducerAttempt(t, attempt)
			if err == nil {
				t.Fatal("forwarded establishment accepted")
			}
			if name == "contained caller" && !errors.Is(err, processplacement.ErrTaskContained) {
				t.Fatalf("err %v, want task containment", err)
			}
			if name == "unstaged context" && !errors.Is(err, ErrForwardedStateUnreadable) {
				t.Fatalf("err %v, want unreadable forwarded state", err)
			}
		})
	}
}
