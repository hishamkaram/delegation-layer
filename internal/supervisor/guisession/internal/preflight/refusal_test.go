package preflight

import (
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession/internal/relay"
)

func TestPreflightRunsOnlyInMatchingGUISession(t *testing.T) {
	now := time.Now()
	const boot = "darwin:boot-session:0f0e0d0c-0b0a-4908-8706-050403020100"
	record := relay.Request{Root: "/state", UID: 501, BootID: boot, DeadlineUnixNano: now.Add(time.Minute).UnixNano()}
	ok := Facts{StateRoot: "/state", UID: 501, BootID: boot, Now: now, Session: macsession.StatusGUI}
	cases := map[string]struct {
		mutate func(*Facts)
		want   string
	}{
		"gui":          {func(*Facts) {}, ""},
		"other root":   {func(f *Facts) { f.StateRoot = "/other" }, relay.FailureInvalidRequest},
		"other user":   {func(f *Facts) { f.UID = 502 }, relay.FailureInvalidRequest},
		"rebooted":     {func(f *Facts) { f.BootID = "darwin:boot-session:1f0e0d0c-0b0a-4908-8706-050403020100" }, relay.FailureBootChanged},
		"expired":      {func(f *Facts) { f.Now = now.Add(time.Hour) }, relay.FailureExpired},
		"ssh session":  {func(f *Facts) { f.Session = macsession.StatusNonGUI }, relay.FailureNotGUISession},
		"unknown kind": {func(f *Facts) { f.Session = macsession.StatusUnknown }, relay.FailureNotGUISession},
	}
	for name, tc := range cases {
		facts := ok
		tc.mutate(&facts)
		if got := Refusal(record, facts); got != tc.want {
			t.Fatalf("%s: got %q want %q", name, got, tc.want)
		}
	}
}
