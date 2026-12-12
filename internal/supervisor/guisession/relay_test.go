package guisession

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

var (
	testRootID  = strings.Repeat("a", 32)
	testContext = infrastructure.LaunchContextReference{SHA256: strings.Repeat("b", 64)}
	testOwner   = infrastructure.EstablishedOwner{
		Owner:            infrastructure.StartupReference{Sequence: 3, Epoch: strings.Repeat("c", 32), IntentSHA256: strings.Repeat("d", 64)},
		InitialResultFor: infrastructure.StartupReference{Sequence: 3, Epoch: strings.Repeat("c", 32), IntentSHA256: strings.Repeat("d", 64)},
	}
)

func TestEnvironmentRoundTripPreservesExactBytes(t *testing.T) {
	for name, environment := range map[string][]string{
		"empty":     {},
		"non-utf-8": {"A=1", "LATIN=caf\xe9", "EMPTY=", "=weird", "B=x=y"},
	} {
		t.Run(name, func(t *testing.T) {
			data, err := encodeEnvironment(environment)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := decodeEnvironment(data)
			if err != nil || !slices.Equal(decoded, environment) || decoded == nil {
				t.Fatalf("decoded %q err %v, want %q", decoded, err, environment)
			}
		})
	}
	if _, err := encodeEnvironment([]string{"A=\x00"}); err == nil {
		t.Fatal("NUL entry accepted")
	}
	if _, err := decodeEnvironment([]byte("A=1")); err == nil {
		t.Fatal("truncated environment accepted")
	}
}

// The omitted initial operation travels as ensure-own, which the owner
// normalizes back to the omitted value; every other operation is unchanged.
func TestRequestWireRoundTripKeepsInitialOperation(t *testing.T) {
	restart := infrastructure.InitialOperation{Kind: infrastructure.InitialRuntimeRestart, RestartFrom: testOwner.Owner}
	for name, tc := range map[string]struct {
		initial, want infrastructure.InitialOperation
	}{
		"omitted": {infrastructure.InitialOperation{}, infrastructure.InitialOperation{Kind: infrastructure.InitialEnsureOwn}},
		"migrate": {infrastructure.InitialOperation{Kind: infrastructure.InitialMigrateOwn}, infrastructure.InitialOperation{Kind: infrastructure.InitialMigrateOwn}},
		"restart": {restart, restart},
	} {
		t.Run(name, func(t *testing.T) {
			p := Params{Root: "/state", RootID: testRootID, UID: 501, Context: testContext, Initial: tc.initial, Deadline: time.Unix(1700000000, 5).UTC()}
			data, err := task.MarshalCanonical(p.request("boot"))
			if err != nil {
				t.Fatal(err)
			}
			var decoded request
			if err = task.DecodeStrict(data, &decoded); err != nil {
				t.Fatal(err)
			}
			if err = decoded.validate(); err != nil {
				t.Fatal(err)
			}
			if decoded.Initial != tc.want || !decoded.deadline().Equal(p.Deadline) || decoded.Context != testContext {
				t.Fatalf("decoded %+v", decoded)
			}
		})
	}
}

func TestResultDistinguishesPreEstablishmentFailures(t *testing.T) {
	for code, noWork := range map[string]bool{
		failureInvalidRequest: true, failureExpired: true, failureBootChanged: true, failureNotGUISession: true, failureEstablishment: false,
	} {
		published := result{Version: wireVersion, Failure: code}
		if err := published.validate(); err != nil || published.startedNoWork() != noWork {
			t.Fatalf("%s: err %v noWork %t", code, err, published.startedNoWork())
		}
	}
	for _, invalid := range []result{
		{Version: wireVersion},
		{Version: wireVersion, Failure: "other"},
		{Version: wireVersion, Failure: failureExpired, Owner: &testOwner},
		{Version: wireVersion, Owner: &infrastructure.EstablishedOwner{}},
	} {
		if invalid.validate() == nil {
			t.Fatalf("accepted %+v", invalid)
		}
	}
}

func TestPreflightRunsOnlyInMatchingGUISession(t *testing.T) {
	now := time.Now()
	const boot = "darwin:boot-session:0f0e0d0c-0b0a-4908-8706-050403020100"
	record := request{Root: "/state", UID: 501, BootID: boot, DeadlineUnixNano: now.Add(time.Minute).UnixNano()}
	ok := helperFacts{stateRoot: "/state", uid: 501, bootID: boot, now: now, session: macsession.StatusGUI}
	cases := map[string]struct {
		mutate func(*helperFacts)
		want   string
	}{
		"gui":          {func(*helperFacts) {}, ""},
		"other root":   {func(f *helperFacts) { f.stateRoot = "/other" }, failureInvalidRequest},
		"other user":   {func(f *helperFacts) { f.uid = 502 }, failureInvalidRequest},
		"rebooted":     {func(f *helperFacts) { f.bootID = "darwin:boot-session:1f0e0d0c-0b0a-4908-8706-050403020100" }, failureBootChanged},
		"expired":      {func(f *helperFacts) { f.now = now.Add(time.Hour) }, failureExpired},
		"ssh session":  {func(f *helperFacts) { f.session = macsession.StatusNonGUI }, failureNotGUISession},
		"unknown kind": {func(f *helperFacts) { f.session = macsession.StatusUnknown }, failureNotGUISession},
	}
	for name, tc := range cases {
		facts := ok
		tc.mutate(&facts)
		if got := preflight(record, facts); got != tc.want {
			t.Fatalf("%s: got %q want %q", name, got, tc.want)
		}
	}
}

func TestReaperRemovesOnlyExpiredRequestsWithoutLiveHelper(t *testing.T) {
	cases := []struct {
		state requestState
		want  bool
	}{
		{requestState{}, false},
		{requestState{expired: true}, true},
		{requestState{expired: true, claimed: true, helperPresent: true}, false},
		{requestState{expired: true, claimed: true}, true},
		{requestState{claimed: true}, false},
	}
	for _, tc := range cases {
		if got := tc.state.removable(); got != tc.want {
			t.Fatalf("%+v removable=%t want %t", tc.state, got, tc.want)
		}
	}
}

func TestRenderJobIsOneShotGUIJobWithEscapedArguments(t *testing.T) {
	data, err := renderJob(label(strings.Repeat("e", 32)), "/opt/a&b/delegate-run", "/state/gui-session/x")
	if err != nil {
		t.Fatal(err)
	}
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.Strict = true
	for {
		if _, err = decoder.Token(); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("plist is not well-formed XML: %v", err)
		}
	}
	text := string(data)
	for _, want := range []string{
		"<string>/opt/a&amp;b/delegate-run</string><string>" + HelperMode + "</string><string>/state/gui-session/x</string>",
		"<key>RunAtLoad</key><true/>", "<key>KeepAlive</key><false/>", "<key>AbandonProcessGroup</key><true/>",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("plist lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "SessionCreate") {
		t.Fatal("job must join the existing GUI session, not create one")
	}
}
