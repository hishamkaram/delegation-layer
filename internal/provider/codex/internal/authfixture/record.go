package authfixture

import (
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	cxauthrecord "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/authrecord"
)

func JWT(t *testing.T, claims any) string {
	t.Helper()
	data, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	return "fixture-header." + base64.RawURLEncoding.EncodeToString(data) + ".fixture-signature"
}

func Auth(t *testing.T, now time.Time, plan string) cxauthrecord.File {
	t.Helper()
	auth := cxauthrecord.File{Mode: "chatgpt", LastRefresh: now.Add(-time.Hour)}
	auth.Tokens.ID = JWT(t, map[string]any{"https://api.openai.com/auth": map[string]string{"chatgpt_plan_type": plan}, "email": "private-fixture@example.invalid"})
	auth.Tokens.Access = JWT(t, map[string]int64{"exp": now.Add(time.Hour).Unix()})
	auth.Tokens.Refresh = "private-fixture-refresh-token"
	auth.Tokens.AccountID = "private-fixture-account"
	return auth
}

func Marshal(t *testing.T, auth cxauthrecord.File) []byte {
	t.Helper()
	data, err := json.Marshal(auth)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
