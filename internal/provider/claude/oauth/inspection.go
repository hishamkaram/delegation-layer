package oauth

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clenv "github.com/hishamkaram/delegation-layer/internal/provider/claude/environment"
	cllegacykey "github.com/hishamkaram/delegation-layer/internal/provider/claude/legacykey"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
)

const (
	InspectionRevision     = "claude-native-oauth-policy-v1"
	CredentialHelper       = "/usr/bin/security"
	claudeSettingsEndpoint = "https://api.anthropic.com/api/claude_code/settings"
	RefreshMargin          = 5 * time.Minute
)

// nativePolicyFacts is the entire persisted projection. Arbitrary native keys,
// tokens, granted scope strings, and server response fields never enter it.
type PolicyFacts struct {
	SchemaVersion  int    `json:"schema_version"`
	Subscription   string `json:"subscription"`
	ExpiresAt      int64  `json:"expires_at"`
	InferenceScope bool   `json:"inference_scope"`
	RemotePolicy   string `json:"remote_policy"`
}

// nativeInspection is retained for reconstructing tasks admitted under the
// historical native-policy contract. Ordinary admission uses the portable
// runtime inspection in profile.go and leaves authentication to the Claude CLI.
func Inspection(environment clenv.Profile) (providerinspection.InspectionDefinition, error) {
	account, err := cllegacykey.Account(environment)
	if err != nil {
		return providerinspection.InspectionDefinition{}, clcontract.UnsupportedNativeFacts()
	}
	helper, err := providercli.LocateCLIPath(CredentialHelper)
	if err != nil {
		return providerinspection.InspectionDefinition{}, clcontract.UnsupportedNativeFacts()
	}
	definition := providerinspection.InspectionDefinition{
		Revision: InspectionRevision, Executable: helper.Path,
		Arguments: []string{"find-generic-password", "-s", "Claude Code-credentials", "-a", account, "-w"},
		Directory: environment.Home, Environment: slices.Clone(environment.Values), OutputLimit: providerinspection.MaxInspectionOutput,
		Remote: &providerinspection.HTTPInspectionDefinition{
			URL: claudeSettingsEndpoint,
			Headers: map[string]string{
				"anthropic-beta": "oauth-2025-04-20", "User-Agent": "claude-cli (external, cli)",
				"Cache-Control": "no-cache", "Pragma": "no-cache",
			},
			Authorization: nativePolicyAuthorization,
			Project:       Project,
		},
	}
	definition, _, err = definition.Snapshot()
	return definition, err
}

func supportedNativeOAuth(data []byte) (nativeOAuthData, error) {
	if !utf8.Valid(data) || controlrecord.ValidateJSONStructure(data) != nil {
		return nativeOAuthData{}, clcontract.UnsupportedNativeFacts()
	}
	oauth, err := decodeNativeOAuth(data)
	if err != nil || !validNativeAccessToken(oauth.AccessToken) || oauth.ExpiresAt <= 0 || !slices.Contains(oauth.Scopes, "user:inference") {
		return nativeOAuthData{}, clcontract.UnsupportedNativeFacts()
	}
	if oauth.SubscriptionType != "pro" && oauth.SubscriptionType != "max" && oauth.SubscriptionType != "team" {
		return nativeOAuthData{}, clcontract.UnsupportedNativeFacts()
	}
	return oauth, nil
}

// validNativeAccessToken enforces RFC 6750 section 2.1's bearer token syntax.
// Padding is allowed only after a nonempty token body.
func validNativeAccessToken(token string) bool {
	token = strings.TrimRight(token, "=")
	if token == "" {
		return false
	}
	for _, ch := range token {
		if ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || strings.ContainsRune("-._~+/", ch) {
			continue
		}
		return false
	}
	return true
}

func nativePolicyAuthorization(native []byte) (string, bool, error) {
	return nativePolicyAuthorizationAt(native, time.Now())
}

func nativePolicyAuthorizationAt(native []byte, now time.Time) (string, bool, error) {
	oauth, err := supportedNativeOAuth(native)
	if err != nil {
		return "", false, err
	}
	if now.IsZero() || !time.UnixMilli(oauth.ExpiresAt).After(now.Add(RefreshMargin)) {
		return "", false, clcontract.UnsupportedNativeFacts()
	}
	if oauth.SubscriptionType != "team" {
		return "", false, nil
	}
	return "Bearer " + oauth.AccessToken, true, nil
}

func Project(native []byte, status int, body []byte) (json.RawMessage, error) {
	oauth, err := supportedNativeOAuth(native)
	if err != nil {
		return nil, err
	}
	facts := PolicyFacts{SchemaVersion: 1, Subscription: oauth.SubscriptionType, ExpiresAt: oauth.ExpiresAt, InferenceScope: true}
	if oauth.SubscriptionType == "team" {
		if !emptyRemotePolicy(status, body) {
			return nil, clcontract.UnsupportedNativeFacts()
		}
		facts.RemotePolicy = "empty"
	} else {
		if status != 0 || len(body) != 0 {
			return nil, clcontract.UnsupportedNativeFacts()
		}
		facts.RemotePolicy = "ineligible"
	}
	return controlrecord.MarshalCanonical(facts)
}

// The pinned native loader treats 204/404 as empty and validates a 200 envelope
// containing uuid/checksum/settings. Other statuses, cache fallbacks, and
// nonempty managed settings cannot qualify this baseline.
func emptyRemotePolicy(status int, body []byte) bool {
	if status == 204 || status == 404 {
		return true
	}
	if status != 200 || !utf8.Valid(body) || controlrecord.ValidateJSONStructure(body) != nil {
		return false
	}
	var envelope map[string]json.RawMessage
	if json.Unmarshal(body, &envelope) != nil || envelope == nil {
		return false
	}
	for _, key := range []string{"uuid", "checksum"} {
		var value *string
		if json.Unmarshal(envelope[key], &value) != nil || value == nil {
			return false
		}
	}
	var settings map[string]json.RawMessage
	return json.Unmarshal(envelope["settings"], &settings) == nil && settings != nil && len(settings) == 0
}

func DecodePolicyFacts(data []byte, requiredUntil time.Time) (PolicyFacts, error) {
	if len(data) > 4096 || !utf8.Valid(data) || controlrecord.ValidateJSONStructure(data) != nil {
		return PolicyFacts{}, clcontract.UnsupportedNativeFacts()
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || len(fields) != 5 {
		return PolicyFacts{}, clcontract.UnsupportedNativeFacts()
	}
	var facts PolicyFacts
	for _, field := range []struct {
		name        string
		destination any
	}{
		{"schema_version", &facts.SchemaVersion},
		{"subscription", &facts.Subscription},
		{"expires_at", &facts.ExpiresAt},
		{"inference_scope", &facts.InferenceScope},
		{"remote_policy", &facts.RemotePolicy},
	} {
		raw, exists := fields[field.name]
		if !exists || string(raw) == "null" || json.Unmarshal(raw, field.destination) != nil {
			return PolicyFacts{}, clcontract.UnsupportedNativeFacts()
		}
	}
	if err := validatePolicyFacts(facts, requiredUntil); err != nil {
		return PolicyFacts{}, err
	}
	return facts, nil
}

func validatePolicyFacts(facts PolicyFacts, requiredUntil time.Time) error {
	if facts.SchemaVersion != 1 || !facts.InferenceScope || requiredUntil.IsZero() || facts.ExpiresAt <= requiredUntil.UnixMilli() {
		return clcontract.UnsupportedNativeFacts()
	}
	if facts.Subscription == "team" && facts.RemotePolicy == "empty" {
		return nil
	}
	if (facts.Subscription == "pro" || facts.Subscription == "max") && facts.RemotePolicy == "ineligible" {
		return nil
	}
	return clcontract.UnsupportedNativeFacts()
}
