package preflightcommand_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	admissionstatic "github.com/hishamkaram/delegation-layer/internal/admission/static"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/preflightcommand"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

var errReached = errors.New("reached provider preparation")

// candidates records the mode that reaches provider preparation and stops there.
type candidates struct{ interactive *[]bool }

func (c candidates) Current(request taskspec.TaskRecord, _ []string) (providercandidate.ProfileCandidate, error) {
	*c.interactive = append(*c.interactive, request.RequestedConfig.Interactive)
	return providercandidate.ProfileCandidate{}, errReached
}

func (candidates) ForTask(taskspec.TaskRecord, *taskmeta.MetaRecord, []string) (providercandidate.ProfileCandidate, bool, error) {
	return providercandidate.ProfileCandidate{}, false, errors.New("preflight has no saved task")
}

func TestPreflightSettlesTheModeADispatchWouldUse(t *testing.T) {
	for _, tc := range []struct {
		name, permission                         string
		interactive, omitted, defaultInteractive bool
		want                                     interactionmode.Mode
		refused                                  bool
	}{
		{"ordinary default", "read-only", false, true, false, interactionmode.Ordinary, false},
		{"interactive default", "read-only", false, true, true, interactionmode.Interactive, false},
		{"explicit ordinary", "read-only", false, false, true, interactionmode.Ordinary, false},
		{"explicit interactive", "read-only", true, false, false, interactionmode.Interactive, false},
		{"default the permission cannot use", "workspace-write", false, true, true, interactionmode.Interactive, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalog, err := commonprovider.NewCatalog(commonprovider.Registration{
				Description: providercontract.Description{
					ID: "fixture:test", SupportedModes: []string{"read-only", "workspace-write"}, Discoverable: true, DefaultInteractive: tc.defaultInteractive,
					SupportedOptions: []string{providercontract.OptionInteractive},
					Interaction:      taskinteraction.InteractionCapabilities{Clarification: true, SupportedModes: []string{"read-only"}},
					ReadOnly:         providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
					Runtime:          providercontract.RuntimeCapability{RequiredFlags: []string{"--fixture"}},
				},
				Prepare: providercandidate.ReadyCandidate(func(taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
					return providerprofile.PreparedProfile{}, errReached
				}),
				Interpreters: []predicate.Interpreter{predicate.FixtureV1()},
			})
			if err != nil {
				t.Fatal(err)
			}
			var prepared []bool
			values := commandinput.Values{Root: filepath.Join(t.TempDir(), "state"), Provider: "fixture:test", Cwd: t.TempDir(), InteractionOmitted: tc.omitted, Config: taskrequest.TaskConfig{Permission: tc.permission, Budget: "1m", Interactive: tc.interactive}}
			response, code, err := preflightcommand.Run(values, func() admissionstatic.StaticOptions {
				return admissionstatic.StaticOptions{Catalog: catalog, Profiles: admissionprofile.NewProfiles(candidates{&prepared}, nil, []string{})}
			})
			if response.InteractionMode != tc.want {
				t.Fatalf("mode = %q, want %q: %v", response.InteractionMode, tc.want, err)
			}
			if tc.refused {
				if code != 2 || err == nil || !strings.Contains(err.Error(), "--interactive=false") || len(prepared) != 0 {
					t.Fatalf("code=%d prepared=%v err=%v, want a corrected-request refusal", code, prepared, err)
				}
				return
			}
			if !errors.Is(err, errReached) || len(prepared) != 1 || interactionmode.Of(prepared[0]) != tc.want {
				t.Fatalf("provider preparation saw %v: %v", prepared, err)
			}
		})
	}
}
