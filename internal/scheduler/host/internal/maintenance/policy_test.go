package maintenance

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
)

const operation = "upgrade-v1:0123456789abcdef0123456789abcdef"

func TestLegacySnapshotRestoresOnlyItsOwnSessionAndNeverEnablesSaving(t *testing.T) {
	old := state{Epoch: strings.Repeat("a", 32), Saved: &policy{OlderThan: "30d"}}
	for _, tc := range []struct {
		age      string
		source   hostretention.Source
		onReplay string
	}{{"", hostretention.Off, ""}, {"30d", hostretention.Temporary, "retention_upgrade_unverified"}} {
		// A pre-policy host ran after the saved owner, so there is no policy
		// binding for its authenticated epoch. Its age is all we can honor.
		owner := Owner{Epoch: strings.Repeat("c", 32), Prior: strings.Repeat("b", 32), Operation: operation}
		req := hostretention.Request{OlderThan: tc.age}
		next, age, err := choose(old, owner, req)
		if err != nil || next.Source != tc.source || age != tc.age || next.Saved != old.Saved || next.Transfer != "" {
			t.Fatalf("legacy handoff selected %+v, age %q, err %v", next, age, err)
		}
		for _, source := range []hostretention.Source{"", tc.source} {
			owner.Epoch = strings.Repeat("d", 32)
			owner.Source = source
			resumed, duration, resumeErr := choose(next, owner, req)
			if resumeErr != nil || resumed.Source != tc.source || duration != tc.age || resumed.Saved != old.Saved || resumed.Transfer != tc.onReplay {
				t.Fatalf("login replay: %+v, %q, %v", resumed, duration, resumeErr)
			}
		}
		requireSavedAfterLegacy(t, next)
	}
}

func requireSavedAfterLegacy(t *testing.T, next state) {
	t.Helper()
	ordinary, age, err := choose(next, Owner{Epoch: strings.Repeat("e", 32)}, hostretention.Request{})
	if err != nil || ordinary.Source != hostretention.Saved || age != "30d" {
		t.Fatalf("legacy handoff overwrote saving: %+v, %q, %v", ordinary, age, err)
	}
}

func TestSavedCheckpointRejectsChangedShapeIdentityOrOutcome(t *testing.T) {
	s := state{Version: 1, RootID: "root-a", Epoch: strings.Repeat("a", 32), Source: hostretention.Saved, Saved: &policy{OlderThan: "30d"}}
	for name, change := range map[string]func(*state){
		"unsupported schema":   func(p *state) { p.Version++ },
		"wrong root":           func(p *state) { p.RootID = "root-b" },
		"invalid epoch":        func(p *state) { p.Epoch = "invalid" },
		"missing saved policy": func(p *state) { p.Saved = nil },
		"invalid duration":     func(p *state) { p.Saved = &policy{OlderThan: "0d"} },
		"invalid start":        func(p *state) { p.Saved = &policy{OlderThan: "30d", Started: "unknown"} },
		"partial replacement":  func(p *state) { p.Operation = operation },
		"unknown source":       func(p *state) { p.Source = "other" },
		"unknown transfer":     func(p *state) { p.Transfer = "other" },
		"disabled transfer":    func(p *state) { p.Source, p.Transfer = hostretention.Off, "joined" },
		"unresolved activation": func(p *state) {
			p.Saved = &policy{OlderThan: "30d", Started: "2026-12-01T10:00:00Z"}
			p.Transfer = "joined"
		},
	} {
		t.Run(name, func(t *testing.T) {
			changed := s
			change(&changed)
			r, err := seal(changed)
			if err != nil {
				t.Fatal(err)
			}
			if err = r.validate(s.RootID); err == nil {
				t.Fatalf("damaged checkpoint accepted: %+v", changed)
			}
		})
	}
	r, err := seal(s)
	if err != nil {
		t.Fatal(err)
	}
	r.State.Saved = &policy{OlderThan: "1m"}
	if err = r.validate(s.RootID); err == nil {
		t.Fatal("accepted a changed policy despite a mismatched checksum")
	}
}

func TestNewHandoffRequiresCompleteAndConsistentEvidence(t *testing.T) {
	s := state{Version: 1, RootID: "root-a", Epoch: strings.Repeat("a", 32), Source: hostretention.Saved, Saved: &policy{OlderThan: "30d"}}
	owner := Owner{RootID: s.RootID, Epoch: strings.Repeat("b", 32), Source: hostretention.Saved, Prior: s.Epoch, Operation: operation}
	check := func(t *testing.T, previous state, o Owner, age string) {
		t.Helper()
		if _, _, err := choose(previous, o, hostretention.Request{OlderThan: age}); !errors.Is(err, protocol.ErrIdentity) {
			t.Fatalf("missing identity refusal for %s with %q: %v", o.Source, age, err)
		}
	}
	check(t, state{}, owner, "30d")
	check(t, s, owner, "1m")
	for _, source := range []hostretention.Source{"", hostretention.Temporary, hostretention.Off} {
		changed := owner
		changed.Source = source
		check(t, s, changed, "30d")
	}
	s.Prior, s.Operation = s.Epoch, operation
	s.Epoch = strings.Repeat("c", 32)
	owner.Operation = "upgrade-v1:" + strings.Repeat("9", 32)
	check(t, s, owner, "30d")
	for _, req := range []hostretention.Request{{Save: true, OlderThan: "30d"}, {Disable: true}} {
		if _, _, err := choose(s, owner, req); !errors.Is(err, hostretention.ErrInvalid) {
			t.Fatalf("handoff accepted a policy mutation: %v", err)
		}
	}
}
