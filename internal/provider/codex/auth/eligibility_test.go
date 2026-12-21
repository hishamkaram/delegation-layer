package auth

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxauthfixture "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/authfixture"
	cxauthrecord "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/authrecord"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
)

func TestPersonalAuthRecognizesOnlyNonCloudPlans(t *testing.T) {
	now := time.Date(2026, 9, 14, 12, 0, 0, 0, time.UTC)
	for _, plan := range []string{"free", "go", "plus", "pro", "prolite"} {
		auth := cxauthfixture.Auth(t, now, plan)
		got, err := inspectPersonalAuth(cxauthfixture.Marshal(t, auth), now, 2*time.Minute)
		if err != nil || got.Plan != plan {
			t.Fatalf("plan %s: %+v %v", plan, got, err)
		}
		data, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "private-fixture") {
			t.Fatal("credential or account identity escaped into eligibility")
		}
	}
	for _, plan := range []string{"", "business", "enterprise", "edu", "unknown", "future-plan"} {
		if _, err := inspectPersonalAuth(cxauthfixture.Marshal(t, cxauthfixture.Auth(t, now, plan)), now, time.Minute); !errors.Is(err, cxcontract.ErrUnsupportedProfile) || errors.Is(err, providercontract.ErrAuthenticationBlocked) {
			t.Fatalf("accepted unverified plan %q: %v", plan, err)
		}
	}
}

func TestPersonalAuthRejectsRefreshWindowsAndAlternateSelection(t *testing.T) {
	now := time.Date(2026, 9, 14, 12, 0, 0, 0, time.UTC)
	cases := map[string]func(*cxauthrecord.File){
		"expiry boundary": func(a *cxauthrecord.File) {
			a.Tokens.Access = cxauthfixture.JWT(t, map[string]int64{"exp": now.Add(8 * time.Minute).Unix()})
		},
		"missing expiry": func(a *cxauthrecord.File) { a.Tokens.Access = cxauthfixture.JWT(t, map[string]string{}) },
		"expired": func(a *cxauthrecord.File) {
			a.Tokens.Access = cxauthfixture.JWT(t, map[string]int64{"exp": now.Add(-time.Hour).Unix()})
		},
		"refresh age boundary":  func(a *cxauthrecord.File) { a.LastRefresh = now.Add(-8*24*time.Hour + 3*time.Minute) },
		"missing refresh":       func(a *cxauthrecord.File) { a.LastRefresh = time.Time{} },
		"future refresh":        func(a *cxauthrecord.File) { a.LastRefresh = now.Add(time.Minute) },
		"alternate mode":        func(a *cxauthrecord.File) { a.Mode = "chatgptAuthTokens" },
		"API key":               func(a *cxauthrecord.File) { value := "private-fixture-api-key"; a.APIKey = &value },
		"agent identity":        func(a *cxauthrecord.File) { a.Agent = json.RawMessage(`"private-fixture-agent"`) },
		"personal access token": func(a *cxauthrecord.File) { a.PersonalToken = json.RawMessage(`"private-fixture-pat"`) },
		"bedrock":               func(a *cxauthrecord.File) { a.BedrockKey = json.RawMessage(`{}`) },
		"bad token":             func(a *cxauthrecord.File) { a.Tokens.ID = "private-fixture-malformed-token" },
		"missing refresh token": func(a *cxauthrecord.File) { a.Tokens.Refresh = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			auth := cxauthfixture.Auth(t, now, "pro")
			mutate(&auth)
			_, err := inspectPersonalAuth(cxauthfixture.Marshal(t, auth), now, 2*time.Minute)
			if !errors.Is(err, cxcontract.ErrUnsupportedProfile) {
				t.Fatalf("expected rejection, got %v", err)
			}
			if strings.Contains(err.Error(), "private-fixture") {
				t.Fatal("authentication error disclosed secret data")
			}
		})
	}
}

func TestAuthDigestContainsEligibilityRatherThanCredentials(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 14, 12, 0, 0, 0, time.UTC)
	auth := cxauthfixture.Auth(t, now, "pro")
	write := func() {
		t.Helper()
		if writeErr := os.WriteFile(filepath.Join(home, "auth.json"), cxauthfixture.Marshal(t, auth), 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	write()
	first, err := PersonalAuthSource(home, now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	auth.Tokens.Refresh = "different-private-fixture-refresh-token"
	auth.Tokens.AccountID = "different-private-fixture-account"
	write()
	second, err := PersonalAuthSource(home, now, time.Minute)
	if err != nil || second != first {
		t.Fatalf("credential bytes changed eligibility receipt: %v", err)
	}
	auth.LastRefresh = now.Add(-2 * time.Hour)
	write()
	third, err := PersonalAuthSource(home, now, time.Minute)
	if err != nil || third.SHA256 == first.SHA256 {
		t.Fatalf("eligibility drift was not bound: %v", err)
	}
}

func TestAuthRejectsAmbiguousDocumentsWithoutEchoingData(t *testing.T) {
	now := time.Now()
	for _, data := range [][]byte{
		[]byte(`{"auth_mode":"chatgpt","auth_mode":"apikey","private-fixture":"secret"}`),
		[]byte(`{"unexpected":"private-fixture-secret"}`),
		[]byte(`null`),
		[]byte("{\"private-fixture\":\"\xff\"}"),
	} {
		_, err := inspectPersonalAuth(data, now, time.Minute)
		if !errors.Is(err, cxcontract.ErrUnsupportedProfile) || strings.Contains(err.Error(), "private-fixture") {
			t.Fatalf("unsafe authentication parse: %v", err)
		}
	}
}
