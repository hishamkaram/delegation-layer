package summary

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/alertrecord"
)

func TestDeliveryIsDerivedFromRecordsAndTheRunner(t *testing.T) {
	for name, tc := range map[string]struct {
		off, claimed bool
		waiting      bool
		result       alertrecord.State
		running      bool
		want         Delivery
	}{
		"channel off":              {off: true, running: true, want: ChannelOff},
		"not tried yet":            {running: true, want: Pending},
		"ended before it tried":    {want: NotSent},
		"open beside damage":       {waiting: true, want: Pending},
		"sent beside damage":       {waiting: true, claimed: true, want: Sending},
		"being sent":               {claimed: true, running: true, want: Sending},
		"crash after the claim":    {claimed: true, want: MayNotHaveArrived},
		"cancelled while it ran":   {claimed: true, result: alertrecord.Uncertain, running: true, want: MayNotHaveArrived},
		"taken":                    {claimed: true, result: alertrecord.Accepted, want: Accepted},
		"refused":                  {claimed: true, result: alertrecord.Failed, running: true, want: Failed},
		"too slow":                 {claimed: true, result: alertrecord.TimedOut, running: true, want: TimedOut},
		"no desktop or no program": {claimed: true, result: alertrecord.Unavailable, running: true, want: Unavailable},
	} {
		t.Run(name, func(t *testing.T) {
			saved := alertrecord.Saved{Waiting: tc.waiting, Claimed: map[alertrecord.Channel]bool{alertrecord.Desktop: tc.claimed}, Results: map[alertrecord.Channel]alertrecord.State{}}
			if tc.result != "" {
				saved.Results[alertrecord.Desktop] = tc.result
			}
			view := Resolve(&alertrecord.History{Session: &alertrecord.Session{Desktop: !tc.off}, Questions: []alertrecord.Saved{saved}}, tc.running)
			question := view.Questions[0]
			if question.Desktop != tc.want || question.Command != ChannelOff || question.Waiting != tc.waiting {
				t.Fatalf("question = %+v, want desktop %q", question, tc.want)
			}
		})
	}
}

func TestViewSaysWhyAlertsAreUnknown(t *testing.T) {
	asked := []alertrecord.Saved{{}}
	if Resolve(nil, true) != nil || Resolve(&alertrecord.History{}, true) != nil {
		t.Error("a task without questions or a session reported alerts")
	}
	if view := Resolve(&alertrecord.History{Questions: asked, Omitted: 2}, true); view.Problem != NotRecorded || view.Questions != nil || view.Omitted != 2 {
		t.Errorf("unrecorded alerts = %+v", view)
	}
	view := Resolve(&alertrecord.History{Session: &alertrecord.Session{SettingUnreadable: true}, Questions: asked}, true)
	if view.Problem != SettingUnreadable || view.Desktop != Off || view.Questions[0].Desktop != ChannelOff {
		t.Errorf("unreadable setting = %+v", view)
	}
}
