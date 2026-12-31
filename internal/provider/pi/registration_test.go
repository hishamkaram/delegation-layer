package pi

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestDescriptionExposesModesAndNativeOptions(t *testing.T) {
	description := Description()
	requirePiDescription(t, description)
	registration := Registration()
	requirePiInterpreters(t, registration)
	if got := picontract.ReferenceForMode(config.ModeWorkspaceWrite); got == (predicateref.PredicateRef{}) || got.Equal(picontract.ReferenceForMode(picontract.ModeReadOnly)) {
		t.Fatalf("workspace-write predicate reference=%+v", got)
	}
}

func TestExactContinuationRequiresSameWorkspace(t *testing.T) {
	predecessor := taskspec.TaskRecord{CanonicalCwd: "/workspace"}
	successor := predecessor
	if err := validateContinuation(predecessor, taskmeta.MetaRecord{}, successor); err != nil {
		t.Fatalf("same-workspace continuation error = %v", err)
	}
	successor.CanonicalCwd = "/other-workspace"
	if err := validateContinuation(predecessor, taskmeta.MetaRecord{}, successor); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("cross-workspace continuation error = %v", err)
	}
	if Registration().ValidateContinuation == nil {
		t.Fatal("Pi registration has no workspace continuation validator")
	}
}

func requirePiDescription(t *testing.T, description providercontract.Description) {
	t.Helper()
	if description.ID != picontract.Provider || !description.Discoverable {
		t.Fatalf("unexpected description: %+v", description)
	}
	if !slices.Equal(description.SupportedModes, []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite}) {
		t.Fatalf("supported modes=%q", description.SupportedModes)
	}
	for _, option := range []string{providercontract.OptionContinuation, providercontract.OptionModel, providercontract.OptionEffort, providercontract.OptionInteractive} {
		if !slices.Contains(description.SupportedOptions, option) {
			t.Fatalf("supported options=%q missing %q", description.SupportedOptions, option)
		}
	}
	// Pi has no way to ask the user, so an interactive task only takes guidance.
	if interaction := description.Interaction; !interaction.Steering || interaction.Clarification || !slices.Equal(interaction.SupportedModes, description.SupportedModes) {
		t.Fatalf("interaction=%+v", interaction)
	}
	if len(description.Runtime.RequiredFlags) == 0 {
		t.Fatal("runtime flag requirements are missing")
	}
}

func requirePiInterpreters(t *testing.T, registration commonprovider.Registration) {
	t.Helper()
	expected := []struct {
		name      string
		reference predicateref.PredicateRef
	}{
		{"current read-only", picontract.ReferenceForMode(picontract.ModeReadOnly)},
		{"current workspace-write", picontract.ReferenceForMode(picontract.ModeWorkspaceWrite)},
		{"interactive read-only", picontract.InteractiveReference(picontract.ModeReadOnly)},
		{"interactive workspace-write", picontract.InteractiveReference(picontract.ModeWorkspaceWrite)},
		{"read-only v9", picontract.ReadOnlyV9Reference()},
		{"workspace-write v9", picontract.WorkspaceWriteV9Reference()},
		{"read-only v6", picontract.ReadOnlyV6Reference()},
		{"workspace-write v8", picontract.WorkspaceWriteV8Reference()},
		{"workspace-write v7", picontract.WorkspaceWriteV7Reference()},
		{"read-only v5", picontract.ReadOnlyV5Reference()},
		{"workspace-write v5", picontract.WorkspaceWriteV5Reference()},
		{"read-only v4", picontract.ReadOnlyV4Reference()},
		{"workspace-write v4", picontract.WorkspaceWriteV4Reference()},
		{"read-only v3", picontract.ReadOnlyV3Reference()},
		{"workspace-write v3", picontract.WorkspaceWriteV3Reference()},
		{"read-only v2", picontract.ReadOnlyV2Reference()},
		{"legacy", picontract.LegacyReference()},
	}
	if registration.Prepare == nil || registration.PrepareExisting == nil || registration.PrepareSuccessor == nil {
		t.Fatalf("registration=%+v", registration)
	}
	registry, err := predicate.New(registration.Interpreters...)
	if err != nil {
		t.Fatalf("invalid or duplicate registered reference: %v", err)
	}
	for _, want := range expected {
		if _, err := registry.Resolve(want.reference); err != nil {
			t.Fatalf("%s interpreter reference is not resolvable: %v", want.name, err)
		}
	}
}

func TestPredicateReferencesRemainStable(t *testing.T) {
	for _, frozen := range []struct {
		name      string
		reference predicateref.PredicateRef
		digest    string
	}{
		{"read-only v2", picontract.ReadOnlyV2Reference(), "ec70ff51fb9ad100dead3efa5775ac0a2d1ee20374d2872643ba468e8fd2d583"},
		{"read-only v1", picontract.LegacyReference(), "e314d5c39aba88f76d104ccc8a91d1265893167866eba1f206d347d67d7d0e45"},
		{"read-only v3", picontract.ReadOnlyV3Reference(), "d99fb715e2c90b413712e860e2a4666bd6687f22a687823ebb236950bbc6b639"},
		{"workspace-write v3", picontract.WorkspaceWriteV3Reference(), "ae54dc7d7985a9a1f4f5f1bf644a6369d88ea4cfda69f7ab310490214fff1a1f"},
		{"read-only v4", picontract.ReadOnlyV4Reference(), "dcb001a0874aadb1dddc034f778b62fbcc5146016f3ecd2ff0c9dca0fe6f11bc"},
		{"read-only v5", picontract.ReadOnlyV5Reference(), "cd9b1fcd05395a13ddda10de45a458bbd1d21200348508214570b6b02797330b"},
		{"workspace-write v4", picontract.WorkspaceWriteV4Reference(), "48f77734d7dcfb2268e4b3b835d9952779026e57bb2fa2d770539fdf4004535d"},
		{"workspace-write v7", picontract.WorkspaceWriteV7Reference(), "2136f5a6611eaa4aaec6f91237b823317b18462046ed29a76c2043abdc632e4f"},
		{"read-only v6", picontract.ReadOnlyV6Reference(), "c46b9cae81cb9ddf21d0882d87df4aaf52fbccce5537c59953d46731d3fdf55c"},
		{"workspace-write v8", picontract.WorkspaceWriteV8Reference(), "6f7c216d7a8bbc7961a8fd7f4dbef1b9c429789ba2d180e4ba052935fd4a382b"},
		{"workspace-write v5", picontract.WorkspaceWriteV5Reference(), "75afe2b6776748249776a8749ecc20865ae5516020828a88f27917667ace405a"},
		{"read-only v9", picontract.ReadOnlyV9Reference(), "fbb7bebfdebf10ec748c51404dde9273dabac73dc17b85f3eed0362ca7538b51"},
		{"workspace-write v9", picontract.WorkspaceWriteV9Reference(), "ed00e30acc7473e113571fc3cd7fd9a2419d06077755ceb807577f3726be2d6b"},
	} {
		if got := frozen.reference.SHA256; got != frozen.digest {
			t.Fatalf("%s digest changed: %s", frozen.name, got)
		}
	}
	for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
		if got := picontract.ReferenceForMode(mode); got.Version != "10" || got.SHA256 != picontract.ContractDigest(mode) {
			t.Fatalf("current %s reference is not bound to v10 contract: %+v", mode, got)
		}
		if picontract.ReferenceForMode(mode).Equal(picontract.PreOutcomeReferenceForMode(mode)) {
			t.Fatalf("prior fresh-default %s predicate was not retained as distinct historical", mode)
		}
	}
	if picontract.WorkspaceWriteV7Reference().Equal(picontract.ReferenceForMode(picontract.ModeWorkspaceWrite)) {
		t.Fatal("workspace-write v7 predicate was not retained as historical")
	}
	if strings.Contains(picontract.Contract(picontract.ModeReadOnly), "Pi workspace-write is not advertised") {
		t.Fatal("current read-only contract retains the historical workspace-write limitation")
	}
}
