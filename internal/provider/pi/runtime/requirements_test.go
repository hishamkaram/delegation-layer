package runtime

import (
	"slices"
	"testing"

	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
)

func TestRuntimeRequirementsCoverAllLaunchFlags(t *testing.T) {
	requirements := RuntimeRequirements(picontract.ModeReadOnly)
	for _, flag := range []string{"--mode", "--tools", "--model", "--thinking", "--session", "--session-dir", "--no-extensions"} {
		if !slices.Contains(requirements.RequiredFlags, flag) {
			t.Fatalf("required flags=%q missing %q", requirements.RequiredFlags, flag)
		}
	}
	if !slices.Equal(requirements.HelpArgs, []string{"--no-extensions"}) {
		t.Fatalf("native Pi help args=%q", requirements.HelpArgs)
	}
	for _, removed := range []string{"--offline"} {
		if slices.Contains(requirements.RequiredFlags, removed) {
			t.Fatalf("native Pi runtime requirements retain removed flag %q", removed)
		}
	}
}

func TestWorkspaceRuntimeRequirementsMatchWorkspaceLaunch(t *testing.T) {
	requirements := RuntimeRequirements(picontract.ModeWorkspaceWrite)
	want := []string{"--mode", "--tools", "--model", "--thinking", "--session"}
	if !slices.Equal(requirements.RequiredFlags, want) {
		t.Fatalf("workspace-write runtime requirements=%q want=%q", requirements.RequiredFlags, want)
	}
	if len(requirements.HelpArgs) != 0 {
		t.Fatalf("workspace-write help args=%q", requirements.HelpArgs)
	}
}

func TestHistoricalNativeRuntimeRequirementsPreserveSnapshot(t *testing.T) {
	requirements := HistoricalNativeRuntimeRequirements()
	want := []string{"--mode", "--tools", "--model", "--thinking", "--session"}
	if len(requirements.HelpArgs) != 0 || !slices.Equal(requirements.RequiredFlags, want) {
		t.Fatalf("historical native runtime requirements=%+v", requirements)
	}
}

func TestWorkspaceWriteV7RuntimeRequirementsPreserveSnapshot(t *testing.T) {
	requirements := WorkspaceWriteV7RuntimeRequirements()
	want := []string{"--mode", "--model", "--thinking", "--session"}
	if len(requirements.HelpArgs) != 0 || !slices.Equal(requirements.RequiredFlags, want) {
		t.Fatalf("workspace-write v7 runtime requirements=%+v", requirements)
	}
}

func TestLegacyRuntimeRequirementsPreserveSnapshotFlagOrder(t *testing.T) {
	requirements := LegacyRuntimeRequirements()
	want := []string{
		"--mode", "--tools", "--model", "--thinking", "--session", "--session-dir", "--no-extensions", "--offline",
	}
	if !slices.Equal(requirements.HelpArgs, []string{"--no-extensions", "--offline"}) || !slices.Equal(requirements.RequiredFlags, want) {
		t.Fatalf("legacy runtime requirements=%+v", requirements)
	}
}
