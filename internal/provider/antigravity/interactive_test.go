package antigravity

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	acpprotocol "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/acp"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func currentOf(mode string, interactive bool) predicateref.PredicateRef {
	if interactive {
		return acpprotocol.NewInterpreter(mode).Reference()
	}
	return printstream.NewRecordPrintInterpreter(mode).Reference()
}

func requireLaunch(t *testing.T, profile providerprofile.PreparedProfile, mode string, interactive bool) {
	t.Helper()
	acp := slices.Contains(profile.Plan.Arguments, "acp")
	bypass := slices.Contains(profile.Plan.Arguments, "--dangerously-skip-permissions")
	if acp != interactive || (profile.Interaction != nil) != interactive || (profile.Identity != nil) == interactive {
		t.Fatalf("interactive=%t launch %q, interaction %t, identity %t", interactive, profile.Plan.Arguments, profile.Interaction != nil, profile.Identity != nil)
	}
	if bypass != (mode == agycontract.ModeWorkspaceWrite) {
		t.Fatalf("%s bypass = %t", mode, bypass)
	}
	if !profile.Plan.Predicate.Equal(currentOf(mode, interactive)) {
		t.Fatalf("contract = %+v", profile.Plan.Predicate)
	}
}

// The mode of each turn alone chooses its launch, whatever the turn before was.
func TestSuccessorModeChoosesTheLaunch(t *testing.T) {
	for _, mode := range []string{agycontract.ModeReadOnly, agycontract.ModeWorkspaceWrite} {
		fixture := newSuccessorFixture(t, mode)
		for _, before := range []bool{false, true} {
			for _, after := range []bool{false, true} {
				predecessor := fixture.meta
				predecessor.Predicate = currentOf(mode, before)
				fixture.request.RequestedConfig.Interactive = after
				successor := fixture.admit(t, PrepareSuccessorCandidate, predecessor)
				requireLaunch(t, successor, mode, after)
				// The admitted turn is rebuilt from its own record unchanged.
				predecessor.Predicate, predecessor.RuntimePreflightSHA256 = successor.Plan.Predicate, successor.RuntimePreflightSHA256
				requireLaunch(t, fixture.admit(t, PrepareExistingCandidate, predecessor), mode, after)
			}
		}
	}
}

func TestInteractiveProbeChecksTheACPCommand(t *testing.T) {
	fixture := newSuccessorFixture(t, agycontract.ModeWorkspaceWrite)
	for _, mode := range []string{agycontract.ModeReadOnly, agycontract.ModeWorkspaceWrite} {
		request := fixture.request
		request.Mode, request.RequestedConfig.Permission, request.RequestedConfig.Interactive = mode, mode, true
		candidate, err := PrepareCandidate(request, os.Environ())
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"--sandbox", "--add-dir"}
		if mode == agycontract.ModeWorkspaceWrite {
			want = append(want, "--dangerously-skip-permissions")
		}
		if runtime := candidate.Inspection.Runtime; !slices.Equal(runtime.HelpArgs, []string{"acp"}) || !slices.Equal(runtime.RequiredFlags, want) {
			t.Fatalf("%s probe = %+v", mode, runtime)
		}
	}
}

func TestInteractiveRefusals(t *testing.T) {
	const mode = agycontract.ModeWorkspaceWrite
	fixture := newSuccessorFixture(t, mode)
	fixture.request.RequestedConfig.Interactive = true

	timed := fixture.request
	timed.RequestedConfig.NativeTimeout = "3s"
	if _, err := PrepareCandidate(timed, os.Environ()); !errors.Is(err, providerpermission.ErrUnsupportedOption) || !strings.Contains(err.Error(), "--native-timeout") {
		t.Errorf("interactive task with a native timeout = %v", err)
	}
	// A record whose output contract is unproven or unknown keeps it, and that
	// contract cannot read agy acp.
	for name, reference := range map[string]predicateref.PredicateRef{"base": printstream.NewPrintInterpreter().Reference(), "none": {}} {
		meta := fixture.meta
		meta.Predicate = reference
		if _, err := PrepareSuccessorCandidate(fixture.request, meta, os.Environ()); !errors.Is(err, providerpermission.ErrUnsupportedOption) {
			t.Errorf("%s predecessor = %v", name, err)
		}
	}
	portable := fixture.meta
	policy := *portable.EffectiveConfig.Policy
	policy.ProfileRevision = agycontract.ProfileRevision
	portable.EffectiveConfig.Policy = &policy
	if _, err := PrepareSuccessorCandidate(fixture.request, portable, os.Environ()); !errors.Is(err, providerpermission.ErrUnsupportedOption) {
		t.Errorf("historical predecessor = %v", err)
	}
	// A record never changes the contract that its own mode needs.
	swapped := fixture.meta
	swapped.Predicate = currentOf(mode, false)
	if _, err := PrepareExistingCandidate(fixture.request, swapped, os.Environ()); !errors.Is(err, agycontract.ErrUnsupportedProfile) {
		t.Errorf("interactive record with the print contract = %v", err)
	}
}
