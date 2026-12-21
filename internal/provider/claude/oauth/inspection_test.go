package oauth

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	cloauthfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/oauthfixture"
)

func TestNativeTeamProjectionRequiresFreshEmptyPolicy(t *testing.T) {
	horizon := time.Unix(2_000_000_000, 0)
	native := cloauthfixture.Native(t, "team", horizon.Add(time.Hour).UnixMilli())
	authorization, required, err := nativePolicyAuthorization(native)
	if err != nil || !required || authorization != "Bearer synthetic-access-secret" {
		t.Fatal("Team fetch authorization missing")
	}
	for _, status := range []int{200, 204, 404} {
		facts, projectErr := Project(native, status, []byte(`{"uuid":"id","checksum":"digest","settings":{}}`))
		if projectErr != nil {
			t.Fatalf("empty status %d: %v", status, projectErr)
		}
		if strings.Contains(string(facts), "secret") || strings.Contains(string(facts), "Token") {
			t.Fatal("native projection leaked secrets")
		}
		decoded, decodeErr := DecodePolicyFacts(facts, horizon)
		if decodeErr != nil || decoded.Subscription != "team" || decoded.RemotePolicy != "empty" {
			t.Fatalf("invalid Team facts: %v", decodeErr)
		}
	}
	for _, test := range []struct {
		status int
		body   string
	}{
		{0, ""},
		{304, ""},
		{401, ""},
		{500, ""},
		{200, `{}`},
		{200, `{"uuid":"x","checksum":"x","settings":{"hooks":{}}}`},
		{200, `{"uuid":null,"checksum":"x","settings":{}}`},
		{200, `{"uuid":"x","checksum":"x","settings":null}`},
		{200, `{"UUID":"x","checksum":"x","settings":{}}`},
		{200, `{"uuid":"x","checksum":"x","settings":{},"settings":{}}`},
	} {
		facts, projectErr := Project(native, test.status, []byte(test.body))
		if facts != nil || !errors.Is(projectErr, clcontract.ErrUnsupportedProfile) {
			t.Fatalf("unsupported policy accepted: status=%d", test.status)
		}
	}
}

func TestNativePersonalProjectionRequiresNoRemoteObservation(t *testing.T) {
	for _, plan := range []string{"pro", "max"} {
		native := cloauthfixture.Native(t, plan, 2_100_000_000_000)
		authorization, required, err := nativePolicyAuthorization(native)
		if err != nil || required || authorization != "" {
			t.Fatal("personal metadata unexpectedly requested network")
		}
		facts, err := Project(native, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = DecodePolicyFacts(facts, time.Unix(2_000_000_000, 0)); err != nil {
			t.Fatal(err)
		}
		if _, err = Project(native, 404, nil); !errors.Is(err, clcontract.ErrUnsupportedProfile) {
			t.Fatal("personal facts accepted unexpected network observation")
		}
	}
}

func TestNativePolicyRejectsMalformedAuthWithoutDiagnostics(t *testing.T) {
	for _, data := range [][]byte{
		cloauthfixture.Native(t, "enterprise", 2_100_000_000_000), cloauthfixture.Native(t, "unknown", 2_100_000_000_000),
		[]byte(`{"claudeAiOauth":{},"claudeAiOauth":{}}`), []byte(`{"ClaudeAiOauth":{}}`), []byte(`null`),
		[]byte(strings.ReplaceAll(string(cloauthfixture.Native(t, "team", 2_100_000_000_000)), "synthetic-access-secret", `synthetic\r\nsecret`)),
	} {
		authorization, required, err := nativePolicyAuthorization(data)
		if authorization != "" || required || !errors.Is(err, clcontract.ErrUnsupportedProfile) {
			t.Fatal("invalid native metadata accepted")
		}
		if strings.Contains(err.Error(), "synthetic") {
			t.Fatal("diagnostic leaked native data")
		}
	}
}

func TestPolicyFactsAreStrictAndExpiryIsNotRenewed(t *testing.T) {
	horizon := time.Unix(2_000_000_000, 0)
	facts, err := Project(cloauthfixture.Native(t, "team", horizon.UnixMilli()), 404, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = DecodePolicyFacts(facts, horizon); !errors.Is(err, clcontract.ErrUnsupportedProfile) {
		t.Fatal("exact expiry boundary accepted")
	}
	valid, err := Project(cloauthfixture.Native(t, "team", horizon.Add(time.Hour).UnixMilli()), 404, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{
		strings.Replace(string(valid), "subscription", "Subscription", 1),
		strings.Replace(string(valid), `"inference_scope":true`, `"inference_scope":null`, 1),
		strings.Replace(string(valid), `"remote_policy":"empty"`, `"remote_policy":"ineligible"`, 1),
		strings.TrimSpace(string(valid))[:len(strings.TrimSpace(string(valid)))-1] + `,"unexpected":"secret"}`,
	} {
		if _, err = DecodePolicyFacts([]byte(invalid), horizon); !errors.Is(err, clcontract.ErrUnsupportedProfile) {
			t.Fatal("unknown or malformed proof accepted")
		}
	}
}

func TestNativeAuthorizationRefusesMalformedTokenBeforeNetwork(t *testing.T) {
	now := time.Unix(2_000_000_000, 0)
	for _, token := range []string{"", " ", "\t", "\n", "secret token", "\u2003", "secret\x7f", "=", "=abc", "abc=def"} {
		t.Run(fmt.Sprintf("token-%x", token), func(t *testing.T) {
			var record map[string]any
			if err := json.Unmarshal(cloauthfixture.Native(t, "team", now.Add(time.Hour).UnixMilli()), &record); err != nil {
				t.Fatal(err)
			}
			oauth, ok := record["claudeAiOauth"].(map[string]any)
			if !ok {
				t.Fatal("invalid test OAuth fixture")
			}
			oauth["accessToken"] = token
			data, err := json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			authorization, required, err := nativePolicyAuthorizationAt(data, now)
			if authorization != "" || required || !errors.Is(err, clcontract.ErrUnsupportedProfile) {
				t.Fatal("malformed credential crossed network authorization boundary")
			}
		})
	}
}

func TestNativeAuthorizationRefusesRefreshBoundaryBeforeNetwork(t *testing.T) {
	now := time.Unix(2_000_000_000, 0)
	for _, untilExpiry := range []time.Duration{-time.Second, 0, RefreshMargin - time.Millisecond, RefreshMargin} {
		native := cloauthfixture.Native(t, "team", now.Add(untilExpiry).UnixMilli())
		authorization, required, err := nativePolicyAuthorizationAt(native, now)
		if authorization != "" || required || !errors.Is(err, clcontract.ErrUnsupportedProfile) {
			t.Fatalf("expiry %s crossed network authorization boundary", untilExpiry)
		}
	}
	native := cloauthfixture.Native(t, "team", now.Add(RefreshMargin+time.Millisecond).UnixMilli())
	authorization, required, err := nativePolicyAuthorizationAt(native, now)
	if err != nil || !required || authorization == "" {
		t.Fatal("fresh credential could not authorize policy inspection")
	}
}

func TestNativeAccessTokenAllowsBearerAlphabetAndTrailingPadding(t *testing.T) {
	for _, token := range []string{"abcABC019-._~+/", "abc=", "abc=="} {
		if !validNativeAccessToken(token) {
			t.Fatal("valid bearer token syntax refused")
		}
	}
}
