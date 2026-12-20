package oauthfixture

import (
	"encoding/json"
	"testing"
)

func Native(t *testing.T, plan string, expiry int64) []byte {
	t.Helper()
	data, err := json.Marshal(map[string]any{"claudeAiOauth": map[string]any{
		"accessToken": "synthetic-access-secret", "refreshToken": "synthetic-refresh-secret",
		"subscriptionType": plan, "expiresAt": expiry, "scopes": []string{"user:inference", "synthetic-unrelated-secret"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return data
}
