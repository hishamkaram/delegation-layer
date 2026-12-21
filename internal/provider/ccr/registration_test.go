package ccr

import (
	"errors"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestRegistrationKeepsCurrentAndHistoricalForegroundRefs(t *testing.T) {
	registration := Registration()
	requireContinuationRegistration(t, registration)
	requireRegisteredReferences(t, registration)
	requireRecoveryChain(t, registration)
}

func TestPreviousReferencesRetainPreChangeContractDigests(t *testing.T) {
	tests := []struct {
		mode string
		want string
	}{
		{mode: config.ModeReadOnly, want: "7da4847f145979d8be524c48f09e2fe3a47379996b547c5a1235c81d07f26761"},
		{mode: config.ModeWorkspaceWrite, want: "3d1b522d19843b2cced090deed9ff95630d7a45a5a26a6fb98c04511b07d94c1"},
	}
	for _, test := range tests {
		t.Run(test.mode, func(t *testing.T) {
			got := ccrcontract.PreviousReference(test.mode)
			if got.SHA256 != test.want {
				t.Fatalf("previous CCR digest=%s want=%s", got.SHA256, test.want)
			}
		})
	}
}

// TestPreAttributionReferencesRetainSealedContractDigests pins the CCR v3/v4
// digests recorded before Claude completion attribution was introduced.
func TestPreAttributionReferencesRetainSealedContractDigests(t *testing.T) {
	tests := []struct {
		name string
		got  predicateref.PredicateRef
		want string
	}{
		{"v4/read-only", ccrcontract.PreAttributionReference(config.ModeReadOnly, true), "5c13f0e77406ce86e146532d163c5f6da74264743b1bdb6ed1ffc0f70a79f502"},
		{"v4-modeled/read-only", ccrcontract.PreAttributionReference(config.ModeReadOnly, false), "6051bed3c949dbf49eab6ced92226a5922f662b2c1c7053b72fbec3982fbdeb3"},
		{"v3/read-only", ccrcontract.PreCredentialReference(config.ModeReadOnly, true), "6dc4f085dd637a370d4a149940f8d90bb1b034de523c01ea4f22a3e0898ae641"},
		{"v3-modeled/read-only", ccrcontract.PreCredentialReference(config.ModeReadOnly, false), "7dd67b21d534d8aae367de6623924c686bd32c07d189d5cec2a4cae0a5831e43"},
		{"v4/workspace-write", ccrcontract.PreAttributionReference(config.ModeWorkspaceWrite, true), "4816a7344a169112b9b969b1339f9b418498cbc6955816d83a046fed419d89c0"},
		{"v4-modeled/workspace-write", ccrcontract.PreAttributionReference(config.ModeWorkspaceWrite, false), "e6d76ecf0ae8bf014713301c1ddc395481158cb7edb71d7a53e207cac79964e3"},
		{"v3/workspace-write", ccrcontract.PreCredentialReference(config.ModeWorkspaceWrite, true), "570f437fbc325941c7ea62d989d74f1c059b05206923978b7d5fb4ed0378e704"},
		{"v3-modeled/workspace-write", ccrcontract.PreCredentialReference(config.ModeWorkspaceWrite, false), "0c8a19bde7e0aa8a0bc14bd3c81f5bb05f5ce7fcf6d08f1449c7cf434471a824"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.got.SHA256 != test.want {
				t.Fatalf("pre-attribution CCR digest=%s want=%s", test.got.SHA256, test.want)
			}
		})
	}
	for _, mode := range []string{config.ModeReadOnly, config.ModeWorkspaceWrite} {
		if ccrcontract.Reference(mode).Version != "ccr-foreground-v7" || ccrcontract.ModeledReference(mode).Version != "ccr-foreground-v7-modeled" ||
			ccrcontract.Reference(mode).Equal(ccrcontract.PreAttributionReference(mode, true)) || ccrcontract.ModeledReference(mode).Equal(ccrcontract.PreAttributionReference(mode, false)) {
			t.Fatalf("attributed CCR references were not versioned: %+v %+v", ccrcontract.Reference(mode), ccrcontract.ModeledReference(mode))
		}
	}
}

// TestScopedReferencesRetainSealedContractDigests pins the CCR v5 digests
// sealed under Claude's scoped policy and strict wire, the frozen v6 digests
// bound to the principal-only advisory contract, and the current v7 digests
// bound to the follow-up contract.
func TestScopedReferencesRetainSealedContractDigests(t *testing.T) {
	for _, test := range []struct {
		got           predicateref.PredicateRef
		version, want string
	}{
		{ccrcontract.ScopedReference(config.ModeReadOnly, true), "ccr-foreground-v5", "54250742f26a4f9e4fe1378d9dad1b85f5e3793d5f4ebdcf7b1ed6e3d96c3a44"},
		{ccrcontract.ScopedReference(config.ModeReadOnly, false), "ccr-foreground-v5-modeled", "7483b129ea91cc745e5a45573df3669a7297b98b8bf43d2c1f28a3edae874f3c"},
		{ccrcontract.ScopedReference(config.ModeWorkspaceWrite, true), "ccr-foreground-v5", "468b9b0e25cd7d9936ef2293197ba6b72f16ac2aa9546eac70f837b7f5fdcb59"},
		{ccrcontract.ScopedReference(config.ModeWorkspaceWrite, false), "ccr-foreground-v5-modeled", "e8413e812488699abb7b6c1695665927dfd39d820cb54ebe380b7cb8cdf4da61"},
		{ccrcontract.AdvisoryReference(config.ModeReadOnly, true), "ccr-foreground-v6", "7076f23f03b4560307f3543c47aa7afe25f6e7f716df9db84f2b66820eb27cdf"},
		{ccrcontract.AdvisoryReference(config.ModeReadOnly, false), "ccr-foreground-v6-modeled", "fcc68c97680afa51aabe05f85319c27352bb267d5063cc560bcc970e2995dcaa"},
		{ccrcontract.AdvisoryReference(config.ModeWorkspaceWrite, true), "ccr-foreground-v6", "fb854fcff38fd76896c85710067517612a1cda601957818fe602b861f36615fd"},
		{ccrcontract.AdvisoryReference(config.ModeWorkspaceWrite, false), "ccr-foreground-v6-modeled", "b66e115dbcaa16aa8d46fdaf6fd64b4489c287b7bc380b65c6d4f7bfd004692e"},
		{ccrcontract.Reference(config.ModeReadOnly), "ccr-foreground-v7", "7447125836ee96e2d8d16760d4dcb90c78d619bf75ef50f6343a012ffaf213cb"},
		{ccrcontract.ModeledReference(config.ModeReadOnly), "ccr-foreground-v7-modeled", "92e13e9d0405eb9b097a78289d9e5e3b017c62f54e48dec8cb1627840732c647"},
		{ccrcontract.Reference(config.ModeWorkspaceWrite), "ccr-foreground-v7", "568f56184cec02f9a853099eaf2a4b3b827baec1df97af735013d02b53ae6a6d"},
		{ccrcontract.ModeledReference(config.ModeWorkspaceWrite), "ccr-foreground-v7-modeled", "e61c42768544e0e79fa71a31cf5594ae31d2ad4115aa18b33c7584956b32f32d"},
	} {
		if test.got.Version != test.version || test.got.SHA256 != test.want {
			t.Fatalf("CCR reference=%+v want %s/%s", test.got, test.version, test.want)
		}
	}
}

func requireContinuationRegistration(t *testing.T, registration commonprovider.Registration) {
	t.Helper()
	if registration.ValidateContinuation == nil {
		t.Fatal("CCR registration has no exact-session continuation validator")
	}
	if slices.Contains(registration.Description.Runtime.RequiredFlags, "--resume-route") {
		t.Fatalf("runtime requirements=%q must not require optional --resume-route", registration.Description.Runtime.RequiredFlags)
	}
}

func requireRegisteredReferences(t *testing.T, registration commonprovider.Registration) {
	t.Helper()
	wanted := []predicateref.PredicateRef{
		ccrcontract.Reference(config.ModeReadOnly), ccrcontract.Reference(config.ModeWorkspaceWrite),
		ccrcontract.ModeledReference(config.ModeReadOnly), ccrcontract.ModeledReference(config.ModeWorkspaceWrite),
		ccrcontract.AdvisoryReference(config.ModeReadOnly, true), ccrcontract.AdvisoryReference(config.ModeWorkspaceWrite, true),
		ccrcontract.AdvisoryReference(config.ModeReadOnly, false), ccrcontract.AdvisoryReference(config.ModeWorkspaceWrite, false),
		ccrcontract.ScopedReference(config.ModeReadOnly, true), ccrcontract.ScopedReference(config.ModeWorkspaceWrite, true),
		ccrcontract.ScopedReference(config.ModeReadOnly, false), ccrcontract.ScopedReference(config.ModeWorkspaceWrite, false),
		ccrcontract.PreAttributionReference(config.ModeReadOnly, true), ccrcontract.PreAttributionReference(config.ModeWorkspaceWrite, true),
		ccrcontract.PreAttributionReference(config.ModeReadOnly, false), ccrcontract.PreAttributionReference(config.ModeWorkspaceWrite, false),
		ccrcontract.PreCredentialReference(config.ModeReadOnly, true), ccrcontract.PreCredentialReference(config.ModeWorkspaceWrite, true),
		ccrcontract.PreCredentialReference(config.ModeReadOnly, false), ccrcontract.PreCredentialReference(config.ModeWorkspaceWrite, false),
		ccrcontract.PreviousReference(config.ModeReadOnly), ccrcontract.PreviousReference(config.ModeWorkspaceWrite),
		ccrcontract.HistoricalReference(config.ModeReadOnly), ccrcontract.HistoricalReference(config.ModeWorkspaceWrite),
		ccrcontract.ProjectionReference(config.ModeReadOnly),
	}
	registry, err := predicate.New(registration.Interpreters...)
	if err != nil {
		t.Fatalf("invalid or duplicate registered reference: %v", err)
	}
	for _, ref := range wanted {
		if _, err := registry.Resolve(ref); err != nil {
			t.Fatalf("required interpreter %+v is not resolvable: %v", ref, err)
		}
	}
}

// requireRecoveryChain asserts the direct recovery matrix: every sealed CCR
// source resolves to exactly one attributed current target, current targets do
// not recover each other, and no frozen reference remains a recovery target.
func requireRecoveryChain(t *testing.T, registration commonprovider.Registration) {
	t.Helper()
	registry, err := predicate.New(registration.Interpreters...)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{config.ModeReadOnly, config.ModeWorkspaceWrite} {
		for _, pair := range ccrRecoveryMatrix(mode) {
			interpreter, resolveErr := registry.ResolveRecovery(pair.source)
			if resolveErr != nil || !interpreter.Target().Equal(pair.target) {
				t.Fatalf("recovery from %+v did not select %+v: %v", pair.source, pair.target, resolveErr)
			}
		}
		// The principal-only advisory references share the current verdict
		// rules, so a recheck could only reject again; they are no source.
		for _, current := range []predicateref.PredicateRef{ccrcontract.Reference(mode), ccrcontract.ModeledReference(mode), ccrcontract.AdvisoryReference(mode, true), ccrcontract.AdvisoryReference(mode, false)} {
			if _, resolveErr := registry.ResolveRecovery(current); !errors.Is(resolveErr, predicate.ErrRecoveryUnsupported) {
				t.Fatalf("reference %s became a recovery source: %v", current.Version, resolveErr)
			}
		}
	}
	requireFrozenReferencesClaimNoRecovery(t, registration)
}

func requireFrozenReferencesClaimNoRecovery(t *testing.T, registration commonprovider.Registration) {
	t.Helper()
	for _, interpreter := range registration.Interpreters {
		recovery, ok := interpreter.(predicate.RecoveryInterpreter)
		version := interpreter.Reference().Version
		if !ok || version == ccrcontract.CurrentPredicateVersion || version == ccrcontract.ModeledPredicateVersion {
			continue
		}
		for _, pair := range ccrRecoveryMatrix(interpreter.Reference().Mode) {
			if recovery.CanRecover(pair.source) {
				t.Fatalf("frozen reference %s still claims recovery of %s", version, pair.source.Version)
			}
		}
	}
}

func ccrRecoveryMatrix(mode string) []struct{ source, target predicateref.PredicateRef } {
	return []struct{ source, target predicateref.PredicateRef }{
		{ccrcontract.ScopedReference(mode, true), ccrcontract.Reference(mode)},
		{ccrcontract.ScopedReference(mode, false), ccrcontract.ModeledReference(mode)},
		{ccrcontract.PreAttributionReference(mode, true), ccrcontract.Reference(mode)},
		{ccrcontract.PreCredentialReference(mode, true), ccrcontract.Reference(mode)},
		{ccrcontract.PreAttributionReference(mode, false), ccrcontract.ModeledReference(mode)},
		{ccrcontract.PreCredentialReference(mode, false), ccrcontract.ModeledReference(mode)},
		{ccrcontract.PreviousReference(mode), ccrcontract.ModeledReference(mode)},
		{ccrcontract.HistoricalReference(mode), ccrcontract.ModeledReference(mode)},
	}
}
