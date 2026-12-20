package upgradetarget

import (
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/catalogref"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/ccrfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordedrun"
	"github.com/hishamkaram/delegation-layer/internal/config"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/ccr"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude"
	claudecontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	claudeidentity "github.com/hishamkaram/delegation-layer/internal/provider/claude/identity"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
)

const (
	// OpenCode is OpenCode's registered provider ID. Its registration
	// comes from the production catalog, so these tests import no OpenCode
	// package.
	OpenCode = "opencode:run"
	// The OpenCode and agy sessions are fixed provider-shaped identifiers; the
	// Claude family derives its session from the root and task identity.
	OpenCodeSession = "ses_01J9K7P2E5S8V1Z3B2C4D6F8G0"
	AGYConversation = "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"
)

// Case is one eligible exact source predicate. A new successor
// created from a predecessor sealed under source must carry the compatible
// current output predicate target; the predecessor itself stays under source.
type Case struct {
	Name     string
	Provider string
	Mode     string
	Source   predicateref.PredicateRef
	Target   predicateref.PredicateRef
	// Route is the CCR launch-help projection recorded for the source: true
	// keeps --resume-route, false keeps the explicit model and provider-only auth.
	Route bool
	// AuthFailure selects the successor evidence whose only revision-dependent
	// result is the classification of agy's authentication envelope.
	AuthFailure bool
	// Revision is the OpenCode run dialect the predecessor record carries.
	Revision string
}

func (c Case) Executable() string {
	switch c.Provider {
	case ccrcontract.Provider:
		return "ccr"
	case OpenCode:
		return "opencode"
	case agycontract.Provider:
		return "agy"
	default:
		return "claude"
	}
}

// ResumeFlag is the provider's exact-session launch argument.
func (c Case) ResumeFlag() string {
	switch c.Provider {
	case agycontract.Provider:
		return "--conversation"
	default:
		return "--resume"
	}
}

// FreshSession is the exact provider session the predecessor records.
func (c Case) FreshSession(rootID, taskID string) (string, error) {
	switch c.Provider {
	case OpenCode:
		return OpenCodeSession, nil
	case agycontract.Provider:
		return AGYConversation, nil
	default:
		return claudeidentity.FreshSessionID(rootID, taskID)
	}
}

func (c Case) Catalog(t *testing.T) commonprovider.Catalog {
	t.Helper()
	if c.Provider == ccrcontract.Provider {
		return ccrfixture.Catalog(t, c.Route)
	}
	return nativecatalog.New()
}

func (c Case) RequestedConfig() taskrequest.TaskConfig {
	config := taskrequest.TaskConfig{Permission: c.Mode, Budget: "1m0s"}
	if c.Provider == ccrcontract.Provider {
		config.Model = "fixture-alias"
	}
	return config
}

func Sources(t *testing.T) []Case {
	t.Helper()
	readTarget := claudecontract.ReferenceForMode(config.ModeReadOnly)
	writeTarget := claudecontract.ReferenceForMode(config.ModeWorkspaceWrite)
	cases := []Case{
		{Name: "claude read-only native-permissions-v3", Provider: claudecontract.Provider, Mode: config.ModeReadOnly, Source: catalogref.Require(t, claude.Registration(), config.ModeReadOnly, "native-permissions-v3", "f1c0aa32cf4b089214f2ac727a5510dde46c923066cccfffb2a912069af3c455"), Target: readTarget},
		{Name: "claude read-only retained native-permissions-v4", Provider: claudecontract.Provider, Mode: config.ModeReadOnly, Source: catalogref.Require(t, claude.Registration(), config.ModeReadOnly, "native-permissions-v4", "f7c1053edce279071b9caa46f727cf196d5998fc05d07afdf9c5378acd9eb25c"), Target: readTarget},
		{Name: "claude write native-permissions-v4", Provider: claudecontract.Provider, Mode: config.ModeWorkspaceWrite, Source: catalogref.Require(t, claude.Registration(), config.ModeWorkspaceWrite, "native-permissions-v4", "dc2c8fb5cef5a1acc568e890705c28add52596398f731b0142284ef176d2e58a"), Target: writeTarget},
		{Name: "claude write retained native-permissions-v5", Provider: claudecontract.Provider, Mode: config.ModeWorkspaceWrite, Source: catalogref.Require(t, claude.Registration(), config.ModeWorkspaceWrite, "native-permissions-v5", "333a689a864dfb03ecd4a6eace97bcf6964fea96768ddbbb86a92d98c4a7a76b"), Target: writeTarget},
		{Name: "claude read-only scoped native-permissions-v4", Provider: claudecontract.Provider, Mode: config.ModeReadOnly, Source: catalogref.Require(t, claude.Registration(), config.ModeReadOnly, "native-permissions-v4", "b3c26a3eae4e39d6a68f55e191b7ac2aa7f05476103ee2d111de0fd873880f0d"), Target: readTarget},
		{Name: "claude write scoped native-permissions-v5", Provider: claudecontract.Provider, Mode: config.ModeWorkspaceWrite, Source: catalogref.Require(t, claude.Registration(), config.ModeWorkspaceWrite, "native-permissions-v5", "27bf2e76be4185559ecaa8cfbd404d81744281298b6a29b6bf99ab4e1f4b1b29"), Target: writeTarget},
	}
	cases = append(cases, ccrOutputUpgradeCases(t)...)
	cases = append(cases, openCodeOutputUpgradeCases(t)...)
	return append(cases, agyOutputUpgradeCases(t)...)
}

// openCodeOutputUpgradeCases pins the native OpenCode revisions 2, 3, and 4 and
// their current revision 5 for both modes, recorded under the opencode-native-v2
// run dialect. Revision 1 is a different plan and probe contract and is never a
// source.
func openCodeOutputUpgradeCases(t *testing.T) []Case {
	t.Helper()
	registration := Registration(t, OpenCode)
	type digests struct{ v2, v3, v4, v5 string }
	byMode := map[string]digests{
		config.ModeReadOnly: {
			"b097c597256043d5776a6fdd7ff526b76cfa19ec058b15ac5160aa54fb1d7352", "4fce81c253212816c6a775938cd2194ad8cac29bfe69ae77a78ae025b170c518",
			"b375397104da62801651c8ad3c2c9f20d6144436264b276b47ae94e2287d7c20", "a5908a2a500a4fc4203b6b16d403e3b2f350380645ee38b4fcdd445ea03b1a3f",
		},
		config.ModeWorkspaceWrite: {
			"08226cfd57f8c882b5866813c849fb06bd802c82d94c992b8e540407e606b147", "7b39a6f70ed5dd6d4a2605ebf5ebe7dc81f4cf7a10e7a95cc5d807baa7666ca6",
			"1bdc5fea3de999a79475b080da565e5c74807f1e7d1b44e944002036772e58c9", "da63dc56abdbe64127c204b3e3afddb3f41f7b9ce12d2d6b2a7c397cee41c8be",
		},
	}
	var cases []Case
	for _, mode := range []string{config.ModeReadOnly, config.ModeWorkspaceWrite} {
		sum := byMode[mode]
		target := catalogref.Require(t, registration, mode, "5", sum.v5)
		for _, source := range []struct{ version, digest string }{{"2", sum.v2}, {"3", sum.v3}, {"4", sum.v4}} {
			cases = append(cases, Case{
				Name: "opencode " + mode + " v" + source.version, Provider: OpenCode, Mode: mode, Revision: recordedrun.NativeV2Revision,
				Source: catalogref.Require(t, registration, mode, source.version, source.digest), Target: target,
			})
		}
	}
	return cases
}

// agyOutputUpgradeCases pins agy's native auth2, auth3, and record-v1 sources
// and the current record-v2 target for both modes. The unproven 1.2.2 base
// revision is never a source.
func agyOutputUpgradeCases(t *testing.T) []Case {
	t.Helper()
	registration := Registration(t, agycontract.Provider)
	const (
		auth2   = "53f1b5368023953447088ecbd4fc36c1b431b0fb376cf76511ed70d943d8138a"
		auth3   = "66f07cc66de3106c3a0869b28c3ce315ecae53062f6a3b76db9b12eaa076a698"
		record1 = "5497017cbe63b0a4181b1b764523f30b9e0ae0230d79c15852c945e9fbfef4b7"
		record2 = "54713d2c06eef693c09d8f08419f6dd2fd4f4802742e71d113df0dfbf1f9c43f"
	)
	var cases []Case
	for _, mode := range []string{config.ModeReadOnly, config.ModeWorkspaceWrite} {
		target := catalogref.Require(t, registration, mode, "print-record-v2", record2)
		for _, source := range []struct{ version, digest string }{{"1.2.2-auth2", auth2}, {"1.2.2-auth3", auth3}, {"print-record-v1", record1}} {
			cases = append(cases, Case{
				Name: "agy " + mode + " " + source.version, Provider: agycontract.Provider, Mode: mode,
				Source: catalogref.Require(t, registration, mode, source.version, source.digest), Target: target,
				AuthFailure: source.version == "print-record-v1",
			})
		}
	}
	return cases
}

// ccrOutputUpgradeCases pins the exact CCR v4 and frozen scoped v5 sources:
// route-preserving and modeled, each read-only and write, with their current
// follow-up v7 targets. The v5 revisions were the targets before the advisory
// wire projection; they are now frozen sources of the same launch shape.
func ccrOutputUpgradeCases(t *testing.T) []Case {
	t.Helper()
	registration := ccr.Registration()
	type revision struct{ version, digest string }
	type spec struct {
		mode    string
		route   bool
		sources []revision
		target  revision
	}
	var cases []Case
	for _, s := range []spec{
		{config.ModeReadOnly, true, []revision{
			{"ccr-foreground-v4", "5c13f0e77406ce86e146532d163c5f6da74264743b1bdb6ed1ffc0f70a79f502"},
			{"ccr-foreground-v5", "54250742f26a4f9e4fe1378d9dad1b85f5e3793d5f4ebdcf7b1ed6e3d96c3a44"},
		}, revision{"ccr-foreground-v7", "7447125836ee96e2d8d16760d4dcb90c78d619bf75ef50f6343a012ffaf213cb"}},
		{config.ModeWorkspaceWrite, true, []revision{
			{"ccr-foreground-v4", "4816a7344a169112b9b969b1339f9b418498cbc6955816d83a046fed419d89c0"},
			{"ccr-foreground-v5", "468b9b0e25cd7d9936ef2293197ba6b72f16ac2aa9546eac70f837b7f5fdcb59"},
		}, revision{"ccr-foreground-v7", "568f56184cec02f9a853099eaf2a4b3b827baec1df97af735013d02b53ae6a6d"}},
		{config.ModeReadOnly, false, []revision{
			{"ccr-foreground-v4-modeled", "6051bed3c949dbf49eab6ced92226a5922f662b2c1c7053b72fbec3982fbdeb3"},
			{"ccr-foreground-v5-modeled", "7483b129ea91cc745e5a45573df3669a7297b98b8bf43d2c1f28a3edae874f3c"},
		}, revision{"ccr-foreground-v7-modeled", "92e13e9d0405eb9b097a78289d9e5e3b017c62f54e48dec8cb1627840732c647"}},
		{config.ModeWorkspaceWrite, false, []revision{
			{"ccr-foreground-v4-modeled", "e6d76ecf0ae8bf014713301c1ddc395481158cb7edb71d7a53e207cac79964e3"},
			{"ccr-foreground-v5-modeled", "e8413e812488699abb7b6c1695665927dfd39d820cb54ebe380b7cb8cdf4da61"},
		}, revision{"ccr-foreground-v7-modeled", "e61c42768544e0e79fa71a31cf5594ae31d2ad4115aa18b33c7584956b32f32d"}},
	} {
		target := catalogref.Require(t, registration, s.mode, s.target.version, s.target.digest)
		for _, source := range s.sources {
			cases = append(cases, Case{
				Name: "ccr " + s.mode + " " + source.version, Provider: ccrcontract.Provider, Mode: s.mode, Route: s.route,
				Source: catalogref.Require(t, registration, s.mode, source.version, source.digest), Target: target,
			})
		}
	}
	return cases
}

func Registration(t *testing.T, id string) commonprovider.Registration {
	t.Helper()
	registration, err := nativecatalog.New().Lookup(id)
	if err != nil {
		t.Fatal(err)
	}
	return registration
}

// SameWire keeps the cases whose public continuation keeps
// the predecessor's launch dialect. The OpenCode rows are historical run
// records: reconstruction, recheck and the frozen-predecessor tests use them,
// while their public continuation migrates to ACP and is owned by
// the app ACP continuation tests.
func SameWire(cases []Case) []Case {
	return slices.DeleteFunc(cases, func(testCase Case) bool { return testCase.Provider == OpenCode })
}

// Controls is one case per distinct current target whose
// source is that target itself.
func Controls(t *testing.T) []Case {
	t.Helper()
	var controls []Case
	seen := map[predicateref.PredicateRef]bool{}
	for _, testCase := range Sources(t) {
		if seen[testCase.Target] {
			continue
		}
		seen[testCase.Target] = true
		testCase.Name = "current " + testCase.Provider + " " + testCase.Mode + " " + testCase.Target.Version
		testCase.Source = testCase.Target
		controls = append(controls, testCase)
	}
	return controls
}

const (
	PredecessorID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	Build         = "output-upgrade-test"
)

// CCR is the CCR subset of the eligible source cases.
func CCR(t *testing.T) []Case {
	t.Helper()
	return slices.DeleteFunc(Sources(t), func(testCase Case) bool { return testCase.Provider != ccrcontract.Provider })
}

// OpenCodeMigrations are the historical OpenCode rows and their run-v5
// controls, each recorded under the run dialect revision: every run predicate
// a sealed predecessor can carry.
func OpenCodeMigrations(t *testing.T, revision string) []Case {
	t.Helper()
	var cases []Case
	for _, testCase := range append(Sources(t), Controls(t)...) {
		if testCase.Provider == OpenCode {
			testCase.Revision = revision
			cases = append(cases, testCase)
		}
	}
	if len(cases) != 8 {
		t.Fatalf("%d OpenCode run sources, want v2, v3, v4 and v5 for both modes", len(cases))
	}
	return cases
}
