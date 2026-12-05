package task

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func TestPermissionDefaultIntentAndLegacyCanonicalBytes(t *testing.T) {
	for _, tc := range []struct {
		name, requested, want string
		intent                *PermissionIntent
	}{
		{name: "local omitted", want: "read-only"},
		{name: "Gateway omitted", want: "unrestricted", intent: &PermissionIntent{Policy: "gateway-v2"}},
		{name: "explicit narrow", requested: "read-only", want: "read-only", intent: &PermissionIntent{Policy: "gateway-v2", Requested: "read-only"}},
		{name: "explicit workspace", requested: "workspace-write", want: "workspace-write", intent: &PermissionIntent{Policy: "gateway-v2", Requested: "workspace-write"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := TaskRecord{Provider: "codex:exec", CanonicalCwd: "/project", RequestedConfig: TaskConfig{Permission: tc.requested, PermissionIntent: tc.intent, Budget: "1s"}}
			if err := NormalizeRequestedConfig(&request); err != nil {
				t.Fatal(err)
			}
			if request.Mode != tc.want || request.RequestedConfig.Permission != tc.want {
				t.Fatalf("resolved %+v", request.RequestedConfig)
			}
			if tc.intent != nil && (request.RequestedConfig.PermissionIntent == tc.intent || *request.RequestedConfig.PermissionIntent != *tc.intent) {
				t.Fatal("normalization lost or shared mutable caller intent")
			}
		})
	}
	legacy := TaskRecord{SchemaVersion: 1, RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32), Provider: "codex:exec", Mode: "read-only", CanonicalCwd: "/project", RequestedConfig: TaskConfig{Permission: "read-only", Budget: "1s"}, BudgetNanos: 1000000000, BriefSHA256: strings.Repeat("c", 64), BriefLength: 5}
	encoded, err := MarshalCanonical(legacy)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"schema_version":1,"root_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","task_id":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","provider":"codex:exec","mode":"read-only","canonical_cwd":"/project","requested_config":{"permission":"read-only","budget":"1s"},"budget_nanos":1000000000,"brief_sha256":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","brief_length":5}` + "\n"
	if string(encoded) != want {
		t.Fatalf("legacy request bytes changed:\n%s", encoded)
	}
	// Independent hashlib.sha256 over the historical literal above.
	if ComputeSHA256(encoded) != "0cb5e521e1b55c670c499422186084781005993b4b001b47d70d5152dadc65f7" {
		t.Fatal("legacy immutable request hash changed")
	}
	for _, intent := range []*PermissionIntent{{Policy: "future"}, {Policy: "gateway-v2", Requested: "bogus"}} {
		if _, err = ResolveRequestedPermission(TaskConfig{PermissionIntent: intent}); err == nil {
			t.Fatal("invalid intent accepted")
		}
	}
	if _, err = ResolveRequestedPermission(TaskConfig{Permission: "read-only", PermissionIntent: &PermissionIntent{Policy: "gateway-v2"}}); !errors.Is(err, ErrIdentityMismatch) {
		t.Fatalf("conflicting effective mode: %v", err)
	}
}

func TestBytePathCanonicalRecordsRoundTripStrictly(t *testing.T) {
	path := "/project/\xff"
	binding := &ConnectorContext{RootToken: strings.Repeat("a", 64), Project: DirectoryIdentity{Path: path, Kind: BytePathDirectoryBinding}, DevicePath: &DevicePathConstraint{Version: 1}}
	request := TaskRecord{SchemaVersion: 1, CanonicalCwd: path, ConnectorContext: binding, Provider: "codex:exec", Mode: "read-only", RequestedConfig: TaskConfig{Permission: "read-only", Budget: "1s"}, BudgetNanos: 1000000000}
	data, err := MarshalCanonical(request)
	if err != nil {
		t.Fatal(err)
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(path))
	if !bytes.Contains(data, []byte(`"canonical_cwd":"","canonical_cwd_base64":"`+encoded+`"`)) || bytes.Contains(data, []byte(`\ufffd`)) {
		t.Fatalf("lossy path serialization: %s", data)
	}
	var restored TaskRecord
	if err = DecodeStrict(data, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.CanonicalCwd != path || restored.ConnectorContext.Project.Path != path || !CompareRequests(&request, &restored) {
		t.Fatal("canonical bytes lost across storage")
	}
	if err = validateTaskConfiguration(&restored); err != nil {
		t.Fatal(err)
	}
	restored.ConnectorContext = nil
	if err = validateTaskConfiguration(&restored); err != nil {
		t.Fatal("saved byte cwd domain validity changed", err)
	}
	for _, raw := range []string{
		`{"path":"/other","path_base64":"` + encoded + `","device":0,"inode":0,"kind":"path-v2"}`,
		`{"path":"","path_base64":"L3Byb2plY3Q=","device":0,"inode":0,"kind":"path-v2"}`,
		`{"path":"","path_base64":"/w==\n","device":0,"inode":0,"kind":"path-v2"}`,
		`{"path":"","path_base64":"` + encoded + `","device":0,"inode":0,"kind":"path-v2","unknown":true}`,
	} {
		var value DirectoryIdentity
		if err = DecodeStrict([]byte(raw), &value); err == nil {
			t.Fatal("invalid dual/encoding/unknown accepted", raw)
		}
	}
}
