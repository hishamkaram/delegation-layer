package profile_test

import (
	"errors"
	"testing"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/provider/internal/profilefixture"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// selectionProfile returns a finalized profile that panics if any configured
// factory is invoked: validation must refuse or accept without side effects.
func selectionProfile(t *testing.T, request taskspec.TaskRecord, protocol, interaction, identity bool) providerprofile.PreparedProfile {
	t.Helper()
	profile := profilefixture.Profile(profilefixture.Plan(request))
	if protocol {
		profile.Protocol = func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.Protocol, error) {
			t.Error("protocol factory was invoked during validation")
			return nil, nil
		}
	}
	if interaction {
		profile.Interaction = func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error) {
			t.Error("interaction factory was invoked during validation")
			return nil, nil
		}
	}
	if identity {
		profile.Identity = func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error) {
			t.Error("identity factory was invoked during validation")
			return nil, nil
		}
	}
	return profile
}

func admissionSelectionProfile(profile providerprofile.PreparedProfile) providerprofile.PreparedProfile {
	profile.ObservedVersion = ""
	profile.RuntimePreflightSHA256 = taskdigest.ComputeSHA256([]byte("capability"))
	profile.Plan.ExecutableSHA256 = taskdigest.ComputeSHA256([]byte("provider"))
	profile.Plan.Environment = []string{}
	return profile
}

func TestPreparedProfileSelectionFollowsCanonicalTable(t *testing.T) {
	cases := []struct {
		name                                    string
		interactive, protocol, interaction, ids bool
		want                                    error
	}{
		{name: "finite", want: nil},
		{name: "finite with identity", ids: true, want: nil},
		{name: "machine protocol", protocol: true, want: nil},
		{name: "machine protocol with identity", protocol: true, ids: true, want: providerpermission.ErrUnsupportedOption},
		{name: "interactive finite", interactive: true, want: providerpermission.ErrUnsupportedOption},
		{name: "interactive machine protocol", interactive: true, protocol: true, want: providerpermission.ErrUnsupportedOption},
		{name: "interactive user channel", interactive: true, interaction: true, want: nil},
		{name: "interactive user channel with historical identity", interactive: true, interaction: true, ids: true, want: nil},
		{name: "interactive both factories", interactive: true, protocol: true, interaction: true, want: providerpermission.ErrUnsupportedOption},
		{name: "non-interactive user channel", interaction: true, want: providerpermission.ErrUnsupportedOption},
		{name: "non-interactive both factories", protocol: true, interaction: true, want: providerpermission.ErrUnsupportedOption},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			request := profilefixture.Request()
			request.RequestedConfig.Interactive = testCase.interactive
			profile := selectionProfile(t, request, testCase.protocol, testCase.interaction, testCase.ids)
			admission := admissionSelectionProfile(profile)
			for name, validate := range map[string]func(taskspec.TaskRecord) error{"Validate": profile.Validate, "ValidateAdmission": admission.ValidateAdmission} {
				err := validate(request)
				if testCase.want == nil && err != nil {
					t.Fatalf("%s refused a canonical selection: %v", name, err)
				}
				if testCase.want != nil && !errors.Is(err, testCase.want) {
					t.Fatalf("%s error=%v, want %v", name, err, testCase.want)
				}
			}
		})
	}
}

func TestPreparedProfileClonesKeepProtocolFactory(t *testing.T) {
	request := profilefixture.Request()
	profile := selectionProfile(t, request, true, false, false)
	if providerprofile.Clone(profile).Protocol == nil {
		t.Fatal("candidate clone dropped the machine protocol factory")
	}
}

type openProtocolFixture struct{}

func (*openProtocolFixture) Start([]byte) ([][]byte, error) { return nil, nil }
func (*openProtocolFixture) Receive([]byte) (exectransport.InteractionUpdate, error) {
	return exectransport.InteractionUpdate{}, nil
}
func (*openProtocolFixture) Complete() error { return nil }
func (*openProtocolFixture) Encode(taskinteraction.InteractionMessage) ([]byte, error) {
	return nil, nil
}

// recordProtocolFixture and userRecordFixture opt into the current record
// trait by embedding the interfaces, so the test never calls their methods.
type recordProtocolFixture struct {
	exectransport.Protocol
	exectransport.CurrentRecordInteractionProtocol
}

func (*recordProtocolFixture) UseRecordCapture() bool { return true }

type userRecordFixture struct {
	exectransport.InteractionProtocol
	exectransport.CurrentRecordInteractionProtocol
}

func (*userRecordFixture) UseRecordCapture() bool { return true }

var errOpenProtocolFault = errors.New("factory fault")

func TestOpenProtocolPassesTheConfiguredValueThroughUnchanged(t *testing.T) {
	machine, user := &openProtocolFixture{}, &openProtocolFixture{}
	expected := tasksession.SessionExpectation{Required: true, ID: "conversation"}
	var gotExpected tasksession.SessionExpectation
	profile := providerprofile.PreparedProfile{Protocol: func(e tasksession.SessionExpectation, _ func(tasksession.SessionIdentity) error) (exectransport.Protocol, error) {
		gotExpected = e
		return machine, nil
	}}
	protocol, interaction, err := profile.OpenProtocol(expected, nil)
	if err != nil || protocol != exectransport.Protocol(machine) || interaction != nil || gotExpected != expected {
		t.Fatalf("machine factory value changed: protocol=%v interaction=%v expected=%+v err=%v", protocol, interaction, gotExpected, err)
	}
	profile = providerprofile.PreparedProfile{Interaction: func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error) {
		return user, nil
	}}
	protocol, interaction, err = profile.OpenProtocol(expected, nil)
	if err != nil || protocol != nil || interaction != exectransport.InteractionProtocol(user) {
		t.Fatalf("interaction factory value changed: protocol=%v interaction=%v err=%v", protocol, interaction, err)
	}
	protocol, interaction, err = providerprofile.PreparedProfile{}.OpenProtocol(expected, nil)
	if err != nil || protocol != nil || interaction != nil {
		t.Fatalf("finite profile selected a protocol: protocol=%v interaction=%v err=%v", protocol, interaction, err)
	}
}

func TestOpenProtocolKeepsOptionalRecordTraits(t *testing.T) {
	record := &recordProtocolFixture{}
	profile := providerprofile.PreparedProfile{Protocol: func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.Protocol, error) {
		return record, nil
	}}
	protocol, _, err := profile.OpenProtocol(tasksession.SessionExpectation{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	current, ok := protocol.(exectransport.CurrentRecordInteractionProtocol)
	if !ok || !current.UseRecordCapture() {
		t.Fatalf("record trait was hidden: %T", protocol)
	}
	profile = providerprofile.PreparedProfile{Interaction: func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error) {
		return &userRecordFixture{}, nil
	}}
	_, interaction, err := profile.OpenProtocol(tasksession.SessionExpectation{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if current, ok = interaction.(exectransport.CurrentRecordInteractionProtocol); !ok || !current.UseRecordCapture() {
		t.Fatalf("interaction record trait was hidden: %T", interaction)
	}
}

func TestOpenProtocolRefusesUnusableFactoryResults(t *testing.T) {
	var typedNil *openProtocolFixture
	cases := []struct {
		name    string
		profile providerprofile.PreparedProfile
		want    error
	}{
		{name: "protocol nil", profile: providerprofile.PreparedProfile{Protocol: func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.Protocol, error) {
			return nil, nil
		}}, want: taskinteraction.ErrInteractionUnavailable},
		{name: "protocol typed nil", profile: providerprofile.PreparedProfile{Protocol: func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.Protocol, error) {
			return typedNil, nil
		}}, want: taskinteraction.ErrInteractionUnavailable},
		{name: "protocol error", profile: providerprofile.PreparedProfile{Protocol: func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.Protocol, error) {
			return nil, errOpenProtocolFault
		}}, want: errOpenProtocolFault},
		{name: "interaction nil", profile: providerprofile.PreparedProfile{Interaction: func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error) {
			return nil, nil
		}}, want: taskinteraction.ErrInteractionUnavailable},
		{name: "interaction typed nil", profile: providerprofile.PreparedProfile{Interaction: func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error) {
			return typedNil, nil
		}}, want: taskinteraction.ErrInteractionUnavailable},
		{name: "interaction error", profile: providerprofile.PreparedProfile{Interaction: func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error) {
			return nil, errOpenProtocolFault
		}}, want: errOpenProtocolFault},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			protocol, interaction, err := testCase.profile.OpenProtocol(tasksession.SessionExpectation{}, nil)
			if !errors.Is(err, testCase.want) || protocol != nil || interaction != nil {
				t.Fatalf("protocol=%v interaction=%v err=%v, want %v", protocol, interaction, err, testCase.want)
			}
		})
	}
}
